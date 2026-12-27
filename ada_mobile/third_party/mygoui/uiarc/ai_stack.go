package uiarc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygostack/ai"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// AIChatOptions configures AIChatThread.
type AIChatOptions struct {
	Label             string
	Placeholder       string
	AssistantAuthor   string
	UserAuthor        string
	ReasoningExpanded bool
	HideCopy          bool
	HideComposer      bool
	Height            float32
	OnSend            func(text string)
	OnApprove         func(req ai.ApprovalRequest)
	OnDeny            func(req ai.ApprovalRequest)
	Style             []s.Attr
}

// AIChatThread renders a Two-Lane 120fps AI conversation view bound to *ai.ChatView.
// Settled history mounts via comparable ai.MessageRef keys with zero updates while tokens
// stream, and the in-flight turn updates per-slot leaf readers inside a FollowEnd ScrollArea.
func AIChatThread(chat *ai.ChatView, opts ...AIChatOptions) ui.Element {
	var options AIChatOptions
	if len(opts) > 0 {
		options = opts[0]
	}
	return aiChatThread(chat, options, nil)
}

func aiChatThread(chat *ai.ChatView, options AIChatOptions, onCommittedRowMount func(ai.MessageRef)) ui.Element {
	if chat == nil {
		panic("mygoui.AIChatThread: nil *ai.ChatView")
	}
	tokens := CurrentTokens()
	scrollState := ui.NewScrollState()
	draft := ui.NewSignal("")

	height := options.Height
	if height <= 0 {
		height = 380
	}
	label := options.Label
	if label == "" {
		label = "Conversation"
	}
	assistantAuthor := options.AssistantAuthor
	if assistantAuthor == "" {
		assistantAuthor = "Assistant"
	}
	userAuthor := options.UserAuthor
	if userAuthor == "" {
		userAuthor = "You"
	}

	return viewerPanel(label, append([]s.Attr{s.Height(height)}, options.Style...), tokens).Children(func() {
		ScrollArea(ScrollAreaOptions{
			Label:     label + " messages",
			FollowEnd: true,
			FadeEdges: true,
			FadeColor: s.Palette.Surface,
			State:     scrollState,
			Style:     []s.Attr{s.Width(s.Fill), s.Grow(1), s.MinHeight(0)},
		}, func() {
			ui.Column().Role(ui.RoleLog).BaseStyle(
				s.Width(s.Fill), s.MinWidth(0), s.Padding(16), s.Gap(14),
			).Children(func() {
				// Lane 1: Settled conversation history (0 updates during token streaming).
				ui.For(chat.CommittedRefs().Get, ai.MessageRef.Key, func(ref ai.MessageRef) {
					if onCommittedRowMount != nil {
						onCommittedRowMount(ref)
					}
					msg, ok := chat.Message(ref.ID)
					if !ok {
						return
					}
					renderAICommittedMessage(msg, assistantAuthor, userAuthor, options, tokens)
				})

				// Connecting indicator before first active slot opens.
				ui.Show(func() bool {
					return chat.Status().Phase == ai.PhaseConnecting && !chat.HasActive()
				}, func() {
					ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10)).Children(func() {
						AvatarWith(assistantAuthor, AvatarOptions{Size: AvatarSM})
						ui.Box().BaseStyle(s.Padding(8, 12), s.Radius(Radii.Control), s.BorderWidth(1)).
							Style(s.Dynamic(func() s.Attr { return chatBubbleColors(ChatAssistant, tokens()) })).
							Children(func() {
								TextShimmer("Thinking...", TextShimmerOptions{
									Style: []s.Attr{s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight)},
								})
							})
					})
				})

				// Lane 2: Active streaming turn + inline human-in-the-loop tool approvals.
				ui.Show(chat.HasActive, func() {
					renderAIActiveTurn(chat, assistantAuthor, options, tokens)
				})

				// Terminal transport/protocol failure recovery banner.
				ui.Show(func() bool { return chat.Status().Phase == ai.PhaseFailed }, func() {
					ui.Row().BaseStyle(
						s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
						s.Width(s.Fill), s.MinWidth(0), s.Gap(10), s.Wrap(true),
						s.Padding(8, 12), s.Radius(Radii.Control), s.BorderWidth(1),
					).Style(s.Dynamic(func() s.Attr {
						t := tokens()
						return s.Of(s.Background(t.Danger.Alpha(.08)), s.BorderColor(t.Danger.Alpha(.28)))
					})).Children(func() {
						ui.Text(func() string {
							msg := strings.TrimSpace(chat.Status().Msg)
							if msg == "" {
								return "Generation failed"
							}
							return msg
						}).BaseStyle(s.FontSize(TypeScale.XS), s.Grow(1), s.MinWidth(0)).
							Style(s.TextColor(func() s.Color { return tokens().Danger }))
						Button("Retry", ButtonOptions{Variant: Secondary, Size: Small}).OnClick(func() {
							_ = chat.Reload()
						})
					})
				})
			})
		})

		if !options.HideComposer {
			renderAIChatComposer(chat, draft, options.Placeholder, options.OnSend, tokens)
		}
	})
}

func renderAICommittedMessage(
	msg ai.Message,
	assistantAuthor string,
	userAuthor string,
	options AIChatOptions,
	tokens func() Tokens,
) {
	if msg.Role == ai.RoleSystem {
		txt := msg.Text()
		if txt == "" {
			return
		}
		ui.Row().BaseStyle(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
			ui.Box().BaseStyle(s.Padding(6, 12), s.Radius(Radii.Pill), s.BorderWidth(1), s.MaxWidth(520)).
				Style(s.Dynamic(func() s.Attr { return chatBubbleColors(ChatSystem, tokens()) })).
				Children(func() {
					ui.Text(txt).BaseStyle(s.FontSize(TypeScale.XS), s.TextAlign(s.Center))
				})
		})
		return
	}

	isUser := msg.Role == ai.RoleUser
	rowJustify := s.Start
	colAlign := s.Start
	bubbleRole := ChatAssistant
	author := assistantAuthor
	if msg.Model != "" && !isUser {
		author = msg.Model
	}
	if isUser {
		rowJustify = s.End
		colAlign = s.End
		bubbleRole = ChatUser
		author = userAuthor
	}

	fullText := msg.Text()

	ui.Row().BaseStyle(
		s.Direction(s.Horizontal), s.Align(s.Start), s.Justify(rowJustify),
		s.Width(s.Fill), s.Gap(10), s.MinWidth(0),
	).Children(func() {
		if !isUser {
			AvatarWith(author, AvatarOptions{Size: AvatarSM})
		}

		ui.Column().BaseStyle(s.Align(colAlign), s.Gap(6), s.MaxWidth(s.Percent(82)), s.MinWidth(0)).Children(func() {
			if !isUser || msg.StopReason != ai.StopNominal {
				ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
					if !isUser {
						ui.Text(author).BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight)).
							Style(s.TextColor(func() s.Color { return tokens().Foreground }))
					}
					switch msg.StopReason {
					case ai.StopAborted:
						BadgeWith("Stopped", BadgeOptions{Tone: BadgeNeutral, Size: Small, Pill: true})
					case ai.StopFailed:
						BadgeWith("Incomplete", BadgeOptions{Tone: BadgeDanger, Size: Small, Pill: true})
					}
					if !isUser && msg.Usage.OutputTokens > 0 {
						ui.Text(fmt.Sprintf("%d tok", msg.Usage.OutputTokens)).
							BaseStyle(s.FontSize(11), s.FontFeatures("tnum")).
							Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
					}
				})
			}

			lastTextIdx := -1
			for i := range msg.Parts {
				if msg.Parts[i].Kind == ai.PartText && msg.Parts[i].Text != "" {
					lastTextIdx = i
				}
			}

			for idx, part := range msg.Parts {
				p := part
				switch p.Kind {
				case ai.PartReasoning:
					if strings.TrimSpace(p.Text) != "" {
						txt := p.Text
						renderAIReasoningDisclosure(func() string { return txt }, options.ReasoningExpanded, tokens)
					}
				case ai.PartText:
					if p.Text == "" {
						continue
					}
					showCopy := !options.HideCopy && idx == lastTextIdx && fullText != ""
					ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.End), s.Gap(6), s.MinWidth(0)).Children(func() {
						if isUser && showCopy {
							iconCopyButton("Copy message", 26, 8, func() string { return fullText }, nil)
						}
						ui.Box().BaseStyle(
							s.Padding(10, 14), s.Radius(16), s.BorderWidth(1), s.MinWidth(0),
						).Style(s.Dynamic(func() s.Attr { return chatBubbleColors(bubbleRole, tokens()) })).
							Children(func() {
								ui.Text(p.Text).
									BaseStyle(s.FontSize(TypeScale.SM), s.LineHeight(1.48), s.MinWidth(0)).
									Selectable()
							})
						if !isUser && showCopy {
							iconCopyButton("Copy message", 26, 8, func() string { return fullText }, nil)
						}
					})
				case ai.PartToolCall:
					renderAICommittedToolPill(p, tokens)
				case ai.PartToolResult:
					if !hasMatchingToolCallPart(msg.Parts, p.ID) {
						renderAICommittedToolPill(p, tokens)
					}
				case ai.PartData, ai.PartSource:
					raw := p.Text
					if len(p.Output) > 0 {
						raw = string(bytes.TrimSpace(p.Output))
					}
					if raw != "" {
						renderAIDataBox(func() string { return raw }, tokens)
					}
				}
			}
		})

		if isUser {
			AvatarWith(author, AvatarOptions{Size: AvatarSM})
		}
	})
}

func renderAIActiveTurn(
	chat *ai.ChatView,
	assistantAuthor string,
	options AIChatOptions,
	tokens func() Tokens,
) {
	authorFn := func() string {
		if m := chat.ActiveModel(); m != "" {
			return m
		}
		return assistantAuthor
	}
	ui.Row().BaseStyle(
		s.Direction(s.Horizontal), s.Align(s.Start), s.Justify(s.Start),
		s.Width(s.Fill), s.Gap(10), s.MinWidth(0),
	).Children(func() {
		AvatarWith(assistantAuthor, AvatarOptions{Size: AvatarSM})

		ui.Column().BaseStyle(s.Align(s.Start), s.Gap(6), s.MaxWidth(s.Percent(82)), s.MinWidth(0)).Children(func() {
			ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Text(authorFn).BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight)).
					Style(s.TextColor(func() s.Color { return tokens().Foreground }))
				ui.Show(func() bool { return chat.Status().Busy() }, func() {
					TextShimmer("Streaming", TextShimmerOptions{
						Style: []s.Attr{s.FontSize(11), s.FontWeight(TypeScale.LabelWeight)},
					})
				})
				ui.Show(func() bool { return chat.Status().Phase == ai.PhaseAwaitingApproval }, func() {
					BadgeWith("Awaiting approval", BadgeOptions{Tone: BadgeWarning, Size: Small, Pill: true})
				})
			})

			ui.For(chat.ActiveSlots().Get, ai.PartSlot.Key, func(slot ai.PartSlot) {
				switch slot.Kind {
				case ai.PartReasoning:
					txt := chat.SlotText(slot.Index)
					renderAIReasoningDisclosure(txt.Get, options.ReasoningExpanded, tokens)
				case ai.PartText:
					txt := chat.SlotText(slot.Index)
					ui.Box().BaseStyle(
						s.Padding(10, 14), s.Radius(16), s.BorderWidth(1), s.MinWidth(0),
					).Style(s.Dynamic(func() s.Attr { return chatBubbleColors(ChatAssistant, tokens()) })).
						Children(func() {
							ui.Text(txt.Get).
								BaseStyle(s.FontSize(TypeScale.SM), s.LineHeight(1.48), s.MinWidth(0)).
								Selectable()
						})
				case ai.PartToolCall:
					renderAIActiveToolPill(chat.SlotTool(slot.Index), tokens)
				case ai.PartData, ai.PartSource:
					renderAIDataBox(chat.SlotText(slot.Index).Get, tokens)
				}
			})

			// Inline human-in-the-loop approval cards.
			ui.For(chat.PendingApprovals().Get, func(r ai.ApprovalRequest) string { return r.CallID }, func(req ai.ApprovalRequest) {
				callReq := req
				ui.Column().BaseStyle(
					s.Width(s.Fill), s.MinWidth(0), s.Padding(10, 12), s.Gap(8),
					s.Radius(Radii.Control), s.BorderWidth(1),
				).Style(s.Dynamic(func() s.Attr {
					t := tokens()
					return s.Of(s.Background(t.Warning.Alpha(.08)), s.BorderColor(t.Warning.Alpha(.30)))
				})).Children(func() {
					ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Wrap(true), s.MinWidth(0)).Children(func() {
						BadgeWith("Approval required", BadgeOptions{Tone: BadgeWarning, Size: Small, Pill: true})
						ui.Text(callReq.ToolName).
							BaseStyle(s.Font("monospace"), s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight)).
							Style(s.TextColor(func() s.Color { return tokens().Foreground }))
					})
					if preview := compactAIJSONPreview(string(callReq.Args)); preview != "" {
						ui.Text(preview).
							BaseStyle(s.Font("monospace"), s.FontSize(11), s.LineHeight(1.38), s.MinWidth(0)).
							Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
					}
					ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
						Button("Approve", ButtonOptions{Variant: Primary, Size: Small}).OnClick(func() {
							if err := chat.ApproveTool(callReq.CallID); err == nil && options.OnApprove != nil {
								options.OnApprove(callReq)
							}
						})
						Button("Deny", ButtonOptions{Variant: Ghost, Size: Small}).OnClick(func() {
							if err := chat.DenyTool(callReq.CallID, "Denied by user"); err == nil && options.OnDeny != nil {
								options.OnDeny(callReq)
							}
						})
					})
				})
			})
		})
	})
}

func renderAIReasoningDisclosure(textFn func() string, defaultOpen bool, tokens func() Tokens) {
	open := ui.NewSignal(defaultOpen)
	ui.Column().BaseStyle(s.MinWidth(0), s.Gap(4)).Children(func() {
		headless.Button("Toggle reasoning").
			Expanded(open.Get).
			BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(5),
				s.Height(24), s.Padding(0, 9), s.Radius(Radii.Pill), s.BorderWidth(1),
				s.AlignSelf(s.Start), s.Cursor(s.CursorPointer), inputMotion,
			).
			Style(s.Dynamic(func() s.Attr {
				t := tokens()
				return s.Of(
					s.Background(t.SurfaceMuted), s.BorderColor(t.BorderSubtle), s.TextColor(t.TextSecondary),
					s.Hover(s.BorderColor(t.BorderStrong), s.TextColor(t.Foreground)),
				)
			})).
			OnClick(func() { open.Set(!open.Peek()) }).
			Children(func() {
				ui.Icon(lucide.BrainCircuit()).BaseStyle(s.Size(12), s.NoShrink(true)).AccessHidden(true)
				ui.Text("Reasoning").BaseStyle(s.FontSize(11), s.FontWeight(TypeScale.LabelWeight))
				rotatingIcon(lucide.ChevronDown, 12, open.Get, 180, tokens)
			})

		ui.Show(open.Get, func() {
			ui.Box().BaseStyle(
				s.Padding(8, 11), s.Radius(Radii.Control), s.BorderWidth(1), s.MinWidth(0),
			).Style(s.Dynamic(func() s.Attr {
				t := tokens()
				return s.Of(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderSubtle))
			})).Children(func() {
				ui.Text(textFn).
					BaseStyle(s.FontSize(TypeScale.XS), s.LineHeight(1.45), s.MinWidth(0)).
					Style(s.TextColor(func() s.Color { return tokens().TextSecondary })).
					Selectable()
			})
		})
	})
}

func renderAICommittedToolPill(p ai.Part, tokens func() Tokens) {
	label, tone := aiToolStatePresentation(p.ToolState, p.Outcome)
	latency := formatAIToolDuration(p.Duration)
	argsPreview := compactAIJSONPreview(string(p.Args))

	ui.Row().BaseStyle(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Wrap(true),
		s.Padding(5, 9), s.Radius(Radii.Control), s.BorderWidth(1), s.MinWidth(0),
	).Style(s.Dynamic(func() s.Attr {
		t := tokens()
		return s.Of(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderSubtle))
	})).Children(func() {
		BadgeWith(label, BadgeOptions{Tone: tone, Size: Small, Pill: true})
		if p.ToolName != "" {
			ui.Text(p.ToolName).
				BaseStyle(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(TypeScale.LabelWeight)).
				Style(s.TextColor(func() s.Color { return tokens().Foreground }))
		}
		if latency != "" {
			BadgeWith(latency, BadgeOptions{Tone: BadgeNeutral, Size: Small, Pill: true})
		}
		if argsPreview != "" {
			ui.Text(argsPreview).
				BaseStyle(s.Font("monospace"), s.FontSize(11), s.SingleLine(true), s.MinWidth(0)).
				Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
		}
	})
}

func renderAIActiveToolPill(tv ui.Reader[ai.ToolCallView], tokens func() Tokens) {
	m := badgeSizeMetrics(Small, true)
	ui.Row().BaseStyle(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Wrap(true),
		s.Padding(5, 9), s.Radius(Radii.Control), s.BorderWidth(1), s.MinWidth(0),
	).Style(s.Dynamic(func() s.Attr {
		t := tokens()
		return s.Of(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderSubtle))
	})).Children(func() {
		ui.Row().BaseStyle(
			compactInline,
			s.MinHeight(m.height), s.Padding(0, m.padX), s.Radius(m.radius), s.BorderWidth(1),
		).Style(s.Dynamic(func() s.Attr {
			cur := tv.Get()
			_, tone := aiToolStatePresentation(cur.State, cur.Outcome)
			bg, fg, _, border := badgeColors(tokens(), tone, false)
			return s.Of(s.Background(bg), s.TextColor(fg), s.BorderColor(border))
		})).Children(func() {
			ui.Text(func() string {
				cur := tv.Get()
				label, _ := aiToolStatePresentation(cur.State, cur.Outcome)
				return label
			}).BaseStyle(s.FontSize(m.fontSize), s.FontWeight(TypeScale.LabelWeight), s.NoWrap(true))
		})

		ui.Text(func() string { return tv.Get().ToolName }).
			BaseStyle(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(TypeScale.LabelWeight)).
			Style(s.TextColor(func() s.Color { return tokens().Foreground }))

		ui.Show(func() bool { return tv.Get().Duration > 0 }, func() {
			BadgeWith(func() string { return formatAIToolDuration(tv.Get().Duration) }, BadgeOptions{
				Tone: BadgeNeutral, Size: Small, Pill: true,
			})
		})

		ui.Show(func() bool { return compactAIJSONPreview(tv.Get().RawArgs) != "" }, func() {
			ui.Text(func() string { return compactAIJSONPreview(tv.Get().RawArgs) }).
				BaseStyle(s.Font("monospace"), s.FontSize(11), s.SingleLine(true), s.MinWidth(0)).
				Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
		})
	})
}

func renderAIDataBox(textFn func() string, tokens func() Tokens) {
	ui.Box().BaseStyle(
		s.Padding(8, 11), s.Radius(Radii.Control), s.BorderWidth(1), s.MinWidth(0),
	).Style(s.Dynamic(func() s.Attr {
		t := tokens()
		return s.Of(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderSubtle))
	})).Children(func() {
		ui.Text(textFn).
			BaseStyle(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.4), s.MinWidth(0)).
			Style(s.TextColor(func() s.Color { return tokens().TextSecondary })).
			Selectable()
	})
}

func renderAIChatComposer(
	chat *ai.ChatView,
	draft *ui.Signal[string],
	placeholder string,
	onSend func(string),
	tokens func() Tokens,
) {
	send := func() {
		if !chat.PeekStatus().CanSend() {
			return
		}
		body := strings.TrimSpace(draft.Peek())
		if body == "" {
			return
		}
		draft.Set("")
		if onSend != nil {
			onSend(body)
			return
		}
		_ = chat.Send(body)
	}
	if placeholder == "" {
		placeholder = "Send a message..."
	}
	canStop := func() bool { return chat.Status().CanStop() }

	ui.Row().BaseStyle(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Width(s.Fill),
		s.Padding(10, 12), s.BorderWidth(1, 0, 0, 0), s.NoShrink(true),
	).Style(s.Dynamic(func() s.Attr {
		t := tokens()
		return s.Of(s.Background(t.Surface), s.BorderColor(t.BorderSubtle))
	})).Children(func() {
		input := TextInput(draft, InputOptions{
			Label:       "Chat message",
			Placeholder: placeholder,
			Style:       []s.Attr{s.Grow(1), s.MinWidth(0), s.MinHeight(ControlHeights.Small), s.Height(ControlHeights.Small)},
		})
		input.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter && k.Mods == 0 {
				if chat.PeekStatus().CanSend() {
					send()
					return true
				}
			}
			return false
		})
		Button("", ButtonOptions{
			Variant: Primary,
			Size:    Small,
			Override: Override{
				Style: []s.Attr{s.Size(ControlHeights.Small), s.MinHeight(ControlHeights.Small), s.Padding(0), s.Radius(Radii.Pill)},
				Content: Slot{
					Render: func() ui.Element {
						return ui.Icon(func() *ui.SVG {
							if canStop() {
								return lucide.Square()
							}
							return lucide.ArrowUp()
						}).BaseStyle(s.Size(14), s.NoShrink(true)).AccessHidden(true)
					},
				},
			},
		}).
			Label(func() string {
				if canStop() {
					return "Stop"
				}
				return "Send message"
			}).
			Disabled(func() bool {
				if canStop() {
					return false
				}
				return !chat.Status().CanSend() || strings.TrimSpace(draft.Get()) == ""
			}).
			OnClick(func() {
				if chat.PeekStatus().CanStop() {
					chat.Stop()
					return
				}
				send()
			})
	})
}

func aiToolStatePresentation(st ai.ToolState, outcome ai.ToolOutcome) (string, BadgeTone) {
	switch st {
	case ai.ToolStreamingArgs:
		return "Streaming", BadgeInfo
	case ai.ToolArgsReady:
		return "Ready", BadgeInfo
	case ai.ToolAwaitingApproval:
		return "Needs approval", BadgeWarning
	case ai.ToolRunning:
		return "Running", BadgeInfo
	case ai.ToolSucceeded:
		return "Done", BadgeSuccess
	case ai.ToolFailed:
		switch outcome {
		case ai.OutcomeDenied:
			return "Denied", BadgeWarning
		case ai.OutcomeCancelled:
			return "Stopped", BadgeNeutral
		default:
			return "Failed", BadgeDanger
		}
	default:
		if outcome == ai.OutcomeOK {
			return "Done", BadgeSuccess
		}
		return "Tool", BadgeNeutral
	}
}

func formatAIToolDuration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	ms := d.Milliseconds()
	if ms < 1 {
		return "<1 ms"
	}
	return fmt.Sprintf("%d ms", ms)
}

func compactAIJSONPreview(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return ""
	}
	var compact bytes.Buffer
	if json.Compact(&compact, []byte(trimmed)) == nil {
		trimmed = compact.String()
	}
	if len(trimmed) <= 72 {
		return trimmed
	}
	runes := 0
	cut := 0
	for i := range trimmed {
		if runes == 69 {
			cut = i
		}
		runes++
		if runes > 72 {
			return trimmed[:cut] + "..."
		}
	}
	return trimmed
}

func hasMatchingToolCallPart(parts []ai.Part, callID string) bool {
	if callID == "" {
		return false
	}
	for i := range parts {
		if parts[i].Kind == ai.PartToolCall && parts[i].ID == callID {
			return true
		}
	}
	return false
}
