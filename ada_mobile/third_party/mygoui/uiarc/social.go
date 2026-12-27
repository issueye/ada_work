package uiarc

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ChatMessageRole distinguishes assistant, user, and system messages in ChatThread.
type ChatMessageRole uint8

const (
	ChatAssistant ChatMessageRole = iota
	ChatUser
	ChatSystem
)

// ChatMessage describes one message item in ChatThread.
type ChatMessage struct {
	ID        string
	Author    string
	Role      ChatMessageRole
	Text      string
	Timestamp string
	Avatar    *ui.Bitmap
	Streaming bool
	Day       string
}

// ChatThreadOptions configures ChatThread.
type ChatThreadOptions struct {
	Label        string
	Placeholder  string
	Typing       func() bool
	TypingLabel  string
	HideCopy     bool
	HideComposer bool
	Height       float32
	OnSend       func(text string)
	ComposerSlot func()
	Style        []s.Attr
}

func chatBubbleColors(role ChatMessageRole, t Tokens) s.Attr {
	switch role {
	case ChatUser:
		return s.Of(s.Background(t.Foreground), s.TextColor(t.Background), s.BorderColor(t.Foreground))
	case ChatSystem:
		return s.Of(s.Background(t.SurfaceMuted), s.TextColor(t.TextSecondary), s.BorderColor(t.BorderSubtle))
	default:
		return s.Of(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground), s.BorderColor(t.BorderSubtle))
	}
}

func renderChatComposer(draft *ui.Signal[string], placeholder string, onSend func(string), tokens func() Tokens) {
	send := func() {
		body := strings.TrimSpace(draft.Peek())
		if body == "" {
			return
		}
		draft.Set("")
		if onSend != nil {
			onSend(body)
		}
	}
	if placeholder == "" {
		placeholder = "Send a message..."
	}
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
				send()
				return true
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
						return ui.Icon(lucide.ArrowUp()).BaseStyle(s.Size(15), s.NoShrink(true)).AccessHidden(true)
					},
				},
			},
		}).Label("Send message").Disabled(func() bool { return strings.TrimSpace(draft.Get()) == "" }).OnClick(send)
	})
}

// ChatThread renders a desktop AI/IM conversation feed with beta.13 ScrollView.FollowEnd,
// AvatarWith, streaming TextShimmer state, copy actions, and an optional message composer.
// Publish a new message slice for edits, with stable unique IDs.
func ChatThread[Messages ui.ListValue[ChatMessage]](messages Messages, options ChatThreadOptions) ui.Element {
	tokens := CurrentTokens()
	scrollState := ui.NewScrollState()
	draft := ui.NewSignal("")

	height := options.Height
	if height <= 0 {
		height = 380
	}
	typingLabel := options.TypingLabel
	if typingLabel == "" {
		typingLabel = "Thinking..."
	}
	label := options.Label
	if label == "" {
		label = "Conversation"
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
				ui.For(messages, func(item ChatMessage) string { return item.ID }, func(item ChatMessage) {
					if item.Day != "" {
						ui.Row().BaseStyle(s.Width(s.Fill), s.Justify(s.Center), s.Padding(2, 0)).Children(func() {
							ui.Box().BaseStyle(s.Padding(3, 10), s.Radius(Radii.Pill), s.BorderWidth(1)).
								Style(s.Dynamic(func() s.Attr {
									t := tokens()
									return s.Of(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderSubtle))
								})).Children(func() {
								ui.Text(item.Day).BaseStyle(s.FontSize(11), s.FontWeight(TypeScale.LabelWeight)).
									Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
							})
						})
					}

					if item.Role == ChatSystem {
						ui.Row().BaseStyle(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
							ui.Box().BaseStyle(s.Padding(6, 12), s.Radius(Radii.Pill), s.BorderWidth(1), s.MaxWidth(520)).
								Style(s.Dynamic(func() s.Attr { return chatBubbleColors(ChatSystem, tokens()) })).
								Children(func() {
									ui.Text(item.Text).BaseStyle(s.FontSize(TypeScale.XS), s.TextAlign(s.Center))
								})
						})
						return
					}

					isUser := item.Role == ChatUser
					rowJustify := s.Start
					if isUser {
						rowJustify = s.End
					}
					ui.Row().BaseStyle(
						s.Direction(s.Horizontal), s.Align(s.Start), s.Justify(rowJustify),
						s.Width(s.Fill), s.Gap(10), s.MinWidth(0),
					).Children(func() {
						if !isUser {
							author := item.Author
							if author == "" {
								author = "Assistant"
							}
							AvatarWith(author, AvatarOptions{Size: AvatarSM, Image: item.Avatar})
						}

						colAlign := s.Start
						if isUser {
							colAlign = s.End
						}
						ui.Column().BaseStyle(s.Align(colAlign), s.Gap(4), s.MaxWidth(s.Percent(78)), s.MinWidth(0)).Children(func() {
							ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8)).Children(func() {
								if item.Author != "" && !isUser {
									ui.Text(item.Author).BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight)).
										Style(s.TextColor(func() s.Color { return tokens().Foreground }))
								}
								if item.Timestamp != "" {
									ui.Text(item.Timestamp).BaseStyle(s.FontSize(11), s.FontFeatures("tnum")).
										Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
								}
								if item.Streaming {
									TextShimmer("Streaming", TextShimmerOptions{
										Style: []s.Attr{s.FontSize(11), s.FontWeight(TypeScale.LabelWeight)},
									})
								}
							})

							ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.End), s.Gap(6), s.MinWidth(0)).Children(func() {
								if isUser && !options.HideCopy {
									iconCopyButton("Copy message", 26, 8, func() string { return item.Text }, nil)
								}
								ui.Box().BaseStyle(
									s.Padding(10, 14), s.Radius(16), s.BorderWidth(1), s.MinWidth(0),
								).Style(s.Dynamic(func() s.Attr { return chatBubbleColors(item.Role, tokens()) })).
									Children(func() {
										ui.Text(item.Text).
											BaseStyle(s.FontSize(TypeScale.SM), s.LineHeight(1.48), s.MinWidth(0)).
											Selectable()
									})
								if !isUser && !options.HideCopy {
									iconCopyButton("Copy message", 26, 8, func() string { return item.Text }, nil)
								}
							})
						})

						if isUser {
							author := item.Author
							if author == "" {
								author = "You"
							}
							AvatarWith(author, AvatarOptions{Size: AvatarSM, Image: item.Avatar})
						}
					})
				})

				if options.Typing != nil {
					ui.Show(options.Typing, func() {
						ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10)).Children(func() {
							AvatarWith("Assistant", AvatarOptions{Size: AvatarSM})
							ui.Box().BaseStyle(s.Padding(8, 12), s.Radius(Radii.Control), s.BorderWidth(1)).
								Style(s.Dynamic(func() s.Attr { return chatBubbleColors(ChatAssistant, tokens()) })).
								Children(func() {
									TextShimmer(typingLabel, TextShimmerOptions{
										Style: []s.Attr{s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight)},
									})
								})
						})
					})
				}
			})
		})

		if options.ComposerSlot != nil {
			options.ComposerSlot()
		} else if !options.HideComposer {
			renderChatComposer(draft, options.Placeholder, options.OnSend, tokens)
		}
	})
}

// CommentAuthor identifies the author of a CommentItem.
type CommentAuthor struct {
	ID     string
	Name   string
	Role   string
	Avatar *ui.Bitmap
}

// CommentReaction represents a single emoji reaction pill on a comment.
type CommentReaction struct {
	Emoji string
	Count int
	Mine  bool
}

// CommentItem describes a comment and its nested replies in CommentThread.
type CommentItem struct {
	ID        string
	Author    CommentAuthor
	Time      string
	Body      string
	Reactions []CommentReaction
	Replies   []CommentItem
	Collapsed bool
}

// CommentThreadOptions configures CommentThread.
type CommentThreadOptions struct {
	Label        string
	Title        string
	Placeholder  string
	HideComposer bool
	OnReply      func(parentID, text string)
	OnReact      func(commentID, emoji string)
	Style        []s.Attr
}

func countCommentsTree(list []CommentItem) int {
	total := 0
	for _, c := range list {
		total += 1 + countCommentsTree(c.Replies)
	}
	return total
}

func toggleCommentReaction(list []CommentItem, id, emoji string) []CommentItem {
	out := slices.Clone(list)
	for i := range out {
		if out[i].ID == id {
			rx := slices.Clone(out[i].Reactions)
			found := false
			for j := range rx {
				if rx[j].Emoji == emoji {
					found = true
					if rx[j].Mine {
						rx[j].Mine = false
						rx[j].Count = max(0, rx[j].Count-1)
					} else {
						rx[j].Mine = true
						rx[j].Count++
					}
					break
				}
			}
			if !found {
				rx = append(rx, CommentReaction{Emoji: emoji, Count: 1, Mine: true})
			}
			out[i].Reactions = rx
			return out
		}
		if len(out[i].Replies) > 0 {
			out[i].Replies = toggleCommentReaction(out[i].Replies, id, emoji)
		}
	}
	return out
}

func appendCommentReply(list []CommentItem, parentID string, reply CommentItem) []CommentItem {
	if parentID == "" {
		return append(slices.Clone(list), reply)
	}
	out := slices.Clone(list)
	for i := range out {
		if out[i].ID == parentID {
			out[i].Collapsed = false
			out[i].Replies = append(slices.Clone(out[i].Replies), reply)
			return out
		}
		if len(out[i].Replies) > 0 {
			out[i].Replies = appendCommentReply(out[i].Replies, parentID, reply)
		}
	}
	return out
}

func setCommentCollapsed(list []CommentItem, id string, collapsed bool) []CommentItem {
	out := slices.Clone(list)
	for i := range out {
		if out[i].ID == id {
			out[i].Collapsed = collapsed
			return out
		}
		if len(out[i].Replies) > 0 {
			out[i].Replies = setCommentCollapsed(out[i].Replies, id, collapsed)
		}
	}
	return out
}

func renderInlineReplyBox(placeholder string, onSubmit func(string), onCancel func()) {
	draft := ui.NewSignal("")
	submit := func() {
		body := strings.TrimSpace(draft.Peek())
		if body == "" {
			return
		}
		draft.Set("")
		onSubmit(body)
	}
	if placeholder == "" {
		placeholder = "Write a reply..."
	}
	ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Width(s.Fill), s.Padding(6, 0, 2, 0)).Children(func() {
		input := TextInput(draft, InputOptions{
			Label:       placeholder,
			Placeholder: placeholder,
			Style:       []s.Attr{s.Grow(1), s.MinWidth(0), s.MinHeight(ControlHeights.Small), s.Height(ControlHeights.Small)},
		})
		input.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter && k.Mods == 0 {
				submit()
				return true
			}
			if k.Key == ui.KeyEscape && k.Mods == 0 && onCancel != nil {
				onCancel()
				return true
			}
			return false
		})
		Button("Reply", ButtonOptions{
			Variant: Primary,
			Size:    Small,
			Override: Override{
				Style: []s.Attr{s.MinHeight(ControlHeights.Small), s.Height(ControlHeights.Small)},
			},
		}).Disabled(func() bool { return strings.TrimSpace(draft.Get()) == "" }).OnClick(submit)
		if onCancel != nil {
			Button("Cancel", ButtonOptions{
				Variant: Ghost,
				Size:    Small,
				Override: Override{
					Style: []s.Attr{s.MinHeight(ControlHeights.Small), s.Height(ControlHeights.Small)},
				},
			}).OnClick(onCancel)
		}
	})
}

func findCommentInTree(list []CommentItem, id string) (CommentItem, bool) {
	for _, c := range list {
		if c.ID == id {
			return c, true
		}
		if len(c.Replies) > 0 {
			if found, ok := findCommentInTree(c.Replies, id); ok {
				return found, true
			}
		}
	}
	return CommentItem{}, false
}

func renderCommentItem(
	item CommentItem,
	depth int,
	replyTarget *ui.Signal[string],
	onReact func(id, emoji string),
	onReply func(parentID, text string),
	onToggleCollapse func(id string, collapsed bool),
	tokens func() Tokens,
) {
	id := item.ID
	hasReplies := len(item.Replies) > 0
	expanded := func() bool { return !item.Collapsed }

	ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Stretch), s.Gap(10), s.Width(s.Fill), s.MinWidth(0)).Children(func() {
		// Left avatar + 1px vertical guide line
		ui.Column().BaseStyle(s.Width(28), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			AvatarWith(item.Author.Name, AvatarOptions{Size: AvatarSM, Image: item.Author.Avatar})
			if hasReplies && expanded() {
				ui.Box().BaseStyle(s.Width(1), s.Grow(1), s.MinHeight(12), s.Margin(6, 0, 2, 0)).
					Style(s.Background(func() s.Color { return tokens().Border })).AccessHidden(true)
			}
		})

		// Right comment body + actions + nested replies
		ui.Column().BaseStyle(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Padding(2, 0, 8, 0)).Children(func() {
			// Author row
			ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Text(item.Author.Name).BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight)).
					Style(s.TextColor(func() s.Color { return tokens().Foreground }))
				if item.Author.Role != "" {
					BadgeWith(item.Author.Role, BadgeOptions{Size: Small, Pill: true, Tone: BadgeNeutral})
				}
				if item.Time != "" {
					ui.Text(item.Time).BaseStyle(s.FontSize(TypeScale.XS), s.FontFeatures("tnum")).
						Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
				}
			})

			// Body
			ui.Text(item.Body).BaseStyle(s.FontSize(TypeScale.SM), s.LineHeight(1.5)).
				Style(s.TextColor(func() s.Color { return tokens().Foreground })).Selectable()

			// Reactions & actions row
			ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.For(item.Reactions, func(r CommentReaction) string { return r.Emoji }, func(reaction CommentReaction) {
					emoji := reaction.Emoji
					headless.Button(fmt.Sprintf("React %s %d", emoji, reaction.Count)).
						Checked(reaction.Mine).
						BaseStyle(
							s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4),
							s.Height(24), s.Padding(0, 8), s.Radius(Radii.Pill), s.BorderWidth(1),
							s.Cursor(s.CursorPointer), inputMotion,
						).
						Style(s.Dynamic(func() s.Attr {
							t := tokens()
							if reaction.Mine {
								return s.Of(s.Background(t.AccentSubtle), s.BorderColor(t.AccentBorder), s.TextColor(t.Foreground))
							}
							return s.Of(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderSubtle), s.TextColor(t.TextSecondary),
								s.Hover(s.BorderColor(t.BorderStrong), s.TextColor(t.Foreground)))
						})).
						OnClick(func() { onReact(id, emoji) }).
						Children(func() {
							ui.Text(emoji).BaseStyle(s.FontSize(12))
							ui.Textf("%d", reaction.Count).
								BaseStyle(s.FontSize(11), s.FontWeight(TypeScale.LabelWeight), s.FontFeatures("tnum"))
						})
				})

				if depth < 3 {
					headless.Button("Reply to "+item.Author.Name).Role(ui.RoleButton).
						BaseStyle(
							s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4),
							s.Height(24), s.Padding(0, 8), s.Radius(Radii.Pill),
							s.Cursor(s.CursorPointer), inputMotion,
						).
						Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
						OnClick(func() {
							if replyTarget.Peek() == id {
								replyTarget.Set("")
							} else {
								replyTarget.Set(id)
							}
						}).
						Children(func() {
							ui.Icon(lucide.CornerDownRight()).BaseStyle(s.Size(12)).AccessHidden(true)
							ui.Text("Reply").BaseStyle(s.FontSize(11), s.FontWeight(TypeScale.LabelWeight))
						})

					if hasReplies {
						toggleText := func() string {
							if expanded() {
								return "Hide replies"
							}
							n := len(item.Replies)
							if n == 1 {
								return "Show 1 reply"
							}
							return fmt.Sprintf("Show %d replies", n)
						}
						headless.Button(toggleText).Role(ui.RoleButton).Expanded(expanded).
							BaseStyle(
								s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4),
								s.Height(24), s.Padding(0, 8), s.Radius(Radii.Pill),
								s.Cursor(s.CursorPointer), inputMotion,
							).
							Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
							OnClick(func() { onToggleCollapse(id, !item.Collapsed) }).
							Children(func() {
								rotatingIcon(lucide.ChevronDown, 12, expanded, 180, tokens)
								ui.Text(toggleText).BaseStyle(s.FontSize(11), s.FontWeight(TypeScale.LabelWeight))
							})
					}
				}
			})

			if depth < 3 {
				// Inline reply composer
				ui.Show(func() bool { return replyTarget.Get() == id }, func() {
					renderInlineReplyBox("Reply to "+item.Author.Name+"...", func(text string) {
						replyTarget.Set("")
						onReply(id, text)
					}, func() {
						replyTarget.Set("")
					})
				})

				// Nested replies
				if hasReplies && expanded() {
					ui.Column().BaseStyle(
						s.Width(s.Fill), s.MinWidth(0), s.Padding(6, 0, 0, 0), s.Gap(4),
						ui.Animate(&ui.Transition{Animation: defaults.Spring.Smooth, Opacity: true, Height: true}),
						s.Enter(s.Collapse(true), s.Opacity(0)),
						s.Exit(s.Collapse(true), s.Opacity(0)),
					).Children(func() {
						ui.For(item.Replies, func(child CommentItem) string { return child.ID }, func(childInit CommentItem) {
							renderCommentItem(childInit, depth+1, replyTarget, onReact, onReply, onToggleCollapse, tokens)
						})
					})
				}
			}
		})
	})
}

// CommentThread renders nested discussion comments with 1px vertical guide lines,
// role badges, toggleable emoji reactions, collapsible replies, and inline reply input.
// Use immutable snapshots with stable unique IDs. Copy changed reply and reaction slices too.
func CommentThread[Comments ui.ListValue[CommentItem]](comments Comments, options CommentThreadOptions) ui.Element {
	tokens := CurrentTokens()
	var controlled *ui.Signal[[]CommentItem]
	if sig, ok := any(comments).(*ui.Signal[[]CommentItem]); ok {
		controlled = sig
	}
	read := readListValue[CommentItem](comments)
	internal := ui.NewSignalFunc(slices.Clone(ui.Untrack(read)), nil)
	if controlled == nil {
		if _, isStatic := any(comments).([]CommentItem); !isStatic {
			ui.WatchFunc(read, func(v, _ []CommentItem) {
				internal.Set(slices.Clone(v))
			}, nil)
		}
	}
	listSig := internal
	if controlled != nil {
		listSig = controlled
	}

	replyTarget := ui.NewSignal("")
	nextSeq := 0

	onReact := func(id, emoji string) {
		listSig.Set(toggleCommentReaction(listSig.Peek(), id, emoji))
		if options.OnReact != nil {
			options.OnReact(id, emoji)
		}
	}
	onReply := func(parentID, text string) {
		cur := listSig.Peek()
		nextSeq++
		replyID := fmt.Sprintf("reply-%d", nextSeq)
		for {
			if _, exists := findCommentInTree(cur, replyID); !exists {
				break
			}
			nextSeq++
			replyID = fmt.Sprintf("reply-%d", nextSeq)
		}
		newComment := CommentItem{
			ID:     replyID,
			Author: CommentAuthor{ID: "me", Name: "You"},
			Time:   "Just now",
			Body:   text,
		}
		listSig.Set(appendCommentReply(cur, parentID, newComment))
		if options.OnReply != nil {
			options.OnReply(parentID, text)
		}
	}
	onToggleCollapse := func(id string, collapsed bool) {
		listSig.Set(setCommentCollapsed(listSig.Peek(), id, collapsed))
	}

	label := options.Label
	if label == "" {
		label = "Comment thread"
	}

	return Surface(func() {
		if options.Title != "" {
			ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Width(s.Fill), s.Padding(0, 0, 10, 0), s.BorderWidth(0, 0, 1, 0)).
				Style(s.BorderColor(func() s.Color { return tokens().BorderSubtle })).
				Children(func() {
					ui.Text(options.Title).BaseStyle(s.FontSize(TypeScale.Base), s.FontWeight(TypeScale.HeadingWeight)).
						Style(s.TextColor(func() s.Color { return tokens().Foreground }))
					BadgeWith(func() string {
						n := countCommentsTree(listSig.Get())
						if n == 1 {
							return "1 comment"
						}
						return fmt.Sprintf("%d comments", n)
					}, BadgeOptions{Size: Small, Pill: true})
				})
		}

		ui.Column().BaseStyle(s.Width(s.Fill), s.MinWidth(0), s.Gap(6), s.Padding(8, 0, 0, 0)).Children(func() {
			ui.For(listSig, func(item CommentItem) string { return item.ID }, func(itemInit CommentItem) {
				renderCommentItem(itemInit, 0, replyTarget, onReact, onReply, onToggleCollapse, tokens)
			})
		})

		if !options.HideComposer {
			ui.Box().BaseStyle(s.Width(s.Fill), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0)).
				Style(s.BorderColor(func() s.Color { return tokens().BorderSubtle })).
				Children(func() {
					placeholder := options.Placeholder
					if placeholder == "" {
						placeholder = "Add a comment..."
					}
					renderInlineReplyBox(placeholder, func(text string) {
						onReply("", text)
					}, nil)
				})
		}
	}, append([]s.Attr{s.Width(s.Fill), s.Padding(18), s.Gap(8), s.Radius(Radii.Panel)}, options.Style...)...).
		Role(ui.RoleGroup).Label(label)
}

// NotificationItem describes a single notification inside NotificationCenter.
type NotificationItem struct {
	ID          string
	Title       string
	Description string
	Time        string
	Read        bool
	Tone        NoticeTone
	Actor       *AvatarItem
}

// NotificationCenterOptions configures NotificationCenter.
type NotificationCenterOptions struct {
	Label         string
	Open          *ui.Signal[bool]
	Placement     ui.Placement
	OnMarkRead    func(id string, read bool)
	OnMarkAllRead func()
	OnDismiss     func(id string)
	OnClearRead   func()
	Trigger       Override
	Style         []s.Attr
}

func countUnreadNotifications(items []NotificationItem) int {
	n := 0
	for _, it := range items {
		if !it.Read {
			n++
		}
	}
	return n
}

// NotificationCenter renders a bell trigger with BadgeAnchor unread count and an
// elevated Popover panel featuring All/Unread SegmentedControl, Mark all read,
// per-item read/dismiss actions, and EmptyState fallback.
// Publish edits as a new slice with stable unique IDs and immutable actor data.
func NotificationCenter(items *ui.Signal[[]NotificationItem], options NotificationCenterOptions) ui.Element {
	tokens := CurrentTokens()
	open := options.Open
	if open == nil {
		open = ui.NewSignal(false)
	}
	filterIdx := ui.NewSignal(0) // 0 = All, 1 = Unread

	unreadSig := ui.NewSignal(countUnreadNotifications(items.Peek())).OwnedWrite()
	ui.Watch(func() int { return countUnreadNotifications(items.Get()) }, func(v, _ int) {
		unreadSig.Set(v)
	})

	placement := options.Placement
	if placement.Side == 0 && placement.Align == 0 && placement.Offset == 0 {
		placement = ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 8}
	}
	label := options.Label
	if label == "" {
		label = "Notifications"
	}

	markRead := func(id string, next bool) {
		list := slices.Clone(items.Peek())
		for i := range list {
			if list[i].ID == id {
				list[i].Read = next
				break
			}
		}
		items.Set(list)
		if options.OnMarkRead != nil {
			options.OnMarkRead(id, next)
		}
	}
	markAllRead := func() {
		list := slices.Clone(items.Peek())
		for i := range list {
			list[i].Read = true
		}
		items.Set(list)
		if options.OnMarkAllRead != nil {
			options.OnMarkAllRead()
		}
	}
	dismissItem := func(id string) {
		list := items.Peek()
		next := make([]NotificationItem, 0, len(list))
		for _, it := range list {
			if it.ID != id {
				next = append(next, it)
			}
		}
		items.Set(next)
		if options.OnDismiss != nil {
			options.OnDismiss(id)
		}
	}
	clearRead := func() {
		list := items.Peek()
		next := make([]NotificationItem, 0, len(list))
		for _, it := range list {
			if !it.Read {
				next = append(next, it)
			}
		}
		items.Set(next)
		if options.OnClearRead != nil {
			options.OnClearRead()
		}
	}

	var triggerBtn ui.Element
	BadgeAnchor(BadgeAnchorOptions{
		Count:    unreadSig,
		HideZero: true,
		Max:      99,
		Tone:     BadgeDanger,
	}, func() {
		override := options.Trigger
		if override.Content.Render == nil {
			override.Content.Render = func() ui.Element {
				return ui.Icon(lucide.Bell()).BaseStyle(s.Size(17), s.NoShrink(true)).AccessHidden(true)
			}
		}
		if len(override.Style) == 0 {
			override.Style = []s.Attr{s.Size(ControlHeights.Small), s.MinHeight(ControlHeights.Small), s.Padding(0), s.Radius(Radii.Control)}
		}
		triggerBtn = Button("", ButtonOptions{
			Variant:  Secondary,
			Size:     Small,
			Override: override,
		}).Label(label).Expanded(open.Get).OnClick(func() {
			open.Set(!open.Peek())
		})
	})

	Popover(triggerBtn, open, PopoverOptions{
		Placement: placement,
		Style: append([]s.Attr{
			s.Width(380), s.MaxWidth(s.Percent(92)), s.Padding(0), s.Gap(0), s.Radius(Radii.Panel), s.Overflow(s.Clip),
		}, options.Style...),
	}, func() {
		// Header
		ui.Row().BaseStyle(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
			s.Width(s.Fill), s.Padding(14, 16, 10, 16),
		).Children(func() {
			ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(label).BaseStyle(s.FontSize(TypeScale.Base), s.FontWeight(TypeScale.HeadingWeight)).
					Style(s.TextColor(func() s.Color { return tokens().Foreground }))
				BadgeWith(func() string {
					return fmt.Sprintf("%d unread", unreadSig.Get())
				}, BadgeOptions{Size: Small, Pill: true})
			})
			headless.Button("Close notifications").
				BaseStyle(shellIconButtonFace, s.Size(28), s.Radius(Radii.Pill)).
				Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
				OnClick(func() { open.Set(false) }).
				Children(func() { ui.Icon(lucide.X()).BaseStyle(s.Size(15)).AccessHidden(true) })
		})

		// Toolbar: All / Unread + Mark all read
		ui.Row().BaseStyle(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
			s.Width(s.Fill), s.Padding(0, 16, 12, 16), s.Gap(8),
			s.BorderWidth(0, 0, 1, 0),
		).Style(s.BorderColor(func() s.Color { return tokens().BorderSubtle })).Children(func() {
			SegmentedControl(filterIdx, Choices{
				Label: "Notification filter",
				Items: []Choice{{Label: "All"}, {Label: "Unread"}},
				Style: []s.Attr{s.MinHeight(32)},
			})
			ui.Show(func() bool { return unreadSig.Get() > 0 }, func() {
				Button("Mark all read", ButtonOptions{
					Variant: Ghost,
					Size:    Small,
					Override: Override{
						Leading: func() {
							ui.Icon(lucide.CheckCheck()).BaseStyle(s.Size(14)).AccessHidden(true)
						},
						Style: []s.Attr{s.MinHeight(30), s.Height(30), s.Padding(0, 8)},
					},
				}).OnClick(markAllRead)
			})
		})

		// Notification list
		visibleMemo := ui.NewMemoFunc(func() []NotificationItem {
			all := items.Get()
			unreadOnly := filterIdx.Get() == 1
			out := make([]NotificationItem, 0, len(all))
			for _, it := range all {
				if !unreadOnly || !it.Read {
					out = append(out, it)
				}
			}
			return out
		}, nil)
		scrollArea(ScrollAreaOptions{
			Label:     label + " list",
			FadeEdges: true,
			Style:     []s.Attr{s.Width(s.Fill), s.MaxHeight(310)},
		}, func() s.Color { return tokens().SurfaceRaised }, func() {
			ui.Column().BaseStyle(s.Width(s.Fill), s.Padding(8), s.Gap(4)).Children(func() {
				ui.Show(func() bool { return len(visibleMemo.Get()) == 0 }, func() {
					ui.Show(func() bool { return filterIdx.Get() == 1 && len(items.Get()) > 0 }, func() {
						EmptyState("Nothing unread", NoticeOptions{
							Description: "You have caught up on all notifications.",
							Override: Override{
								Trailing: func() {
									Button("View all", ButtonOptions{Size: Small, Variant: Secondary}).OnClick(func() {
										filterIdx.Set(0)
									})
								},
								Style: []s.Attr{s.Padding(24, 16)},
							},
						})
					}, func() {
						EmptyState("All clear", NoticeOptions{
							Description: "New updates will appear here.",
							Override:    Override{Style: []s.Attr{s.Padding(24, 16)}},
						})
					})
				}, func() {
					ui.For(visibleMemo, func(it NotificationItem) string { return it.ID }, func(item NotificationItem) {
						id := item.ID
						ui.Row().BaseStyle(
							s.Direction(s.Horizontal), s.Align(s.Start), s.Gap(10),
							s.Width(s.Fill), s.Padding(10), s.Radius(Radii.Control-4), s.BorderWidth(1),
							inputMotion,
						).Style(s.Dynamic(func() s.Attr {
							t := tokens()
							if !item.Read {
								return s.Of(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderSubtle))
							}
							return s.Of(s.Background(s.Transparent), s.BorderColor(s.Transparent), s.Hover(s.Background(t.SurfaceMuted)))
						})).Children(func() {
							if item.Actor != nil {
								AvatarWith(item.Actor.Name, AvatarOptions{Size: AvatarSM, Image: item.Actor.Image, Status: item.Actor.Status})
							} else {
								ui.Box().BaseStyle(s.Size(28), s.Radius(Radii.Pill), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
									Style(s.Dynamic(func() s.Attr {
										t := tokens()
										c := noticeToneColor(t, item.Tone)
										return s.Of(s.Background(t.Surface.MixOklab(c, .12)), s.TextColor(c))
									})).
									Children(func() {
										ui.Icon(noticeIcons[item.Tone]()).BaseStyle(s.Size(14)).AccessHidden(true)
									})
							}

							ui.Column().BaseStyle(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
								ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Width(s.Fill)).Children(func() {
									ui.Text(item.Title).
										BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight), s.Grow(1), s.MinWidth(0), s.MaxLines(1)).
										Style(s.TextColor(func() s.Color { return tokens().Foreground }))
									if !item.Read {
										ui.Box().BaseStyle(s.Size(7), s.Radius(Radii.Pill), s.NoShrink(true)).
											Style(s.Background(func() s.Color { return tokens().Info })).AccessHidden(true)
									}
									if item.Time != "" {
										ui.Text(item.Time).
											BaseStyle(s.FontSize(11), s.FontFeatures("tnum"), s.NoWrap(true), s.NoShrink(true)).
											Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
									}
								})
								if item.Description != "" {
									ui.Text(item.Description).
										BaseStyle(s.FontSize(TypeScale.XS), s.LineHeight(1.4)).
										Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
								}
								ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.MarginTop(2)).Children(func() {
									actionText := "Mark read"
									if item.Read {
										actionText = "Mark unread"
									}
									headless.Button(actionText+" "+item.Title).
										BaseStyle(s.Padding(2, 6), s.Radius(6), s.Cursor(s.CursorPointer), inputMotion).
										Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
										OnClick(func() { markRead(id, !item.Read) }).
										Children(func() {
											ui.Text(actionText).BaseStyle(s.FontSize(11), s.FontWeight(TypeScale.LabelWeight))
										})
									headless.Button("Dismiss "+item.Title).
										BaseStyle(s.Padding(2, 6), s.Radius(6), s.Cursor(s.CursorPointer), inputMotion).
										Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
										OnClick(func() { dismissItem(id) }).
										Children(func() {
											ui.Text("Dismiss").BaseStyle(s.FontSize(11), s.FontWeight(TypeScale.LabelWeight))
										})
								})
							})
						})
					})
				})
			})
		})

		// Footer when there are read notifications
		readCount := func() int {
			all := items.Get()
			return len(all) - countUnreadNotifications(all)
		}
		hasRead := func() bool {
			return readCount() > 0
		}
		ui.Show(hasRead, func() {
			ui.Row().BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
				s.Width(s.Fill), s.Padding(10, 16), s.BorderWidth(1, 0, 0, 0),
			).Style(s.Dynamic(func() s.Attr {
				t := tokens()
				return s.Of(s.Background(t.SurfaceMuted.Alpha(.5)), s.BorderColor(t.BorderSubtle))
			})).Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf("%d read", readCount())
				}).BaseStyle(s.FontSize(TypeScale.XS), s.FontFeatures("tnum")).
					Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
				Button("Clear read", ButtonOptions{
					Variant: Ghost,
					Size:    Small,
					Override: Override{
						Style: []s.Attr{s.MinHeight(28), s.Height(28), s.Padding(0, 8)},
					},
				}).OnClick(clearRead)
			})
		})
	})

	return triggerBtn
}
