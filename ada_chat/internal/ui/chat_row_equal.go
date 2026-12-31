package ui

// 行快照廉价 Equal(卡顿修复批2):替代 reflect.DeepEqual
// 深扫——字符串走内容比对(同底层指针快路)、切片/嵌套
// 指针同底层直接判等。用途:不缓存行(流式/图片/产出)
// 折算后与上一行比对复用指针;transcriptSnapshot.Equal
// 供桥等值判定(行指针逐项比)。新增行字段必须同步进
// Equal,否则变化会被误判等值吞掉。

import "slices"

// Equal 是 transcriptSnapshot 的桥等值判定:行指针逐项等。
func (s *transcriptSnapshot) Equal(other *transcriptSnapshot) bool {
	if s == other {
		return true
	}
	if s == nil || other == nil {
		return false
	}
	return s.SessionID == other.SessionID && s.Empty == other.Empty &&
		s.EmptyTitle == other.EmptyTitle && s.EmptyDesc == other.EmptyDesc &&
		s.HiddenEarlier == other.HiddenEarlier &&
		slices.Equal(s.Rows, other.Rows)
}

// Equal 报告两行展示内容是否全同。
func (r *messageSnap) Equal(other *messageSnap) bool {
	if r == other {
		return true
	}
	if r == nil || other == nil {
		return false
	}
	a, b := r, other
	if a.ID != b.ID || a.Label != b.Label || a.Mode != b.Mode ||
		a.UserName != b.UserName || a.AssistantName != b.AssistantName ||
		a.TimeLabel != b.TimeLabel || a.Streaming != b.Streaming ||
		a.StreamingLabel != b.StreamingLabel ||
		a.BotIcon != b.BotIcon || a.BotColor != b.BotColor ||
		a.HasBot != b.HasBot || a.Text != b.Text ||
		a.StreamTail != b.StreamTail || a.RouteNote != b.RouteNote ||
		a.ProcessLabel != b.ProcessLabel || a.ProcessTone != b.ProcessTone ||
		a.ProcessIcon != b.ProcessIcon || a.ProcessOpen != b.ProcessOpen ||
		a.FinalText != b.FinalText || a.HasFinal != b.HasFinal ||
		a.TailLoading != b.TailLoading || a.SpinOnly != b.SpinOnly ||
		a.Ack != b.Ack || a.StatusLabel != b.StatusLabel ||
		a.NoticeLabel != b.NoticeLabel || a.RetryLabel != b.RetryLabel ||
		a.FooterSlot != b.FooterSlot || a.A2UISig != b.A2UISig ||
		a.ShowActions != b.ShowActions || a.Confirm != b.Confirm {
		return false
	}
	return slices.Equal(a.BubbleLines, b.BubbleLines) &&
		slices.Equal(a.Images, b.Images) &&
		slices.Equal(a.Parts, b.Parts) &&
		toolSnapsEqual(a.Tools, b.Tools) &&
		reportSnapEqual(a.Report, b.Report) &&
		compactSnapEqual(a.Compact, b.Compact) &&
		foldSnapEqual(a.AgentCheck, b.AgentCheck) &&
		continueSnapEqual(a.Continue, b.Continue)
}

func toolSnapsEqual(a, b []toolSnap) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) > 0 && &a[0] == &b[0] {
		return true
	}
	for i := range a {
		x, y := &a[i], &b[i]
		if x.ID != y.ID || x.Name != y.Name || x.Param != y.Param ||
			x.Stat != y.Stat || x.State != y.State || x.Open != y.Open ||
			x.Took != y.Took || x.HasChange != y.HasChange ||
			x.ArgsPretty != y.ArgsPretty ||
			x.SubagentLabel != y.SubagentLabel ||
			x.RunningText != y.RunningText ||
			x.ResultKind != y.ResultKind || x.ResultText != y.ResultText ||
			x.ResultLang != y.ResultLang || x.ResultBOM != y.ResultBOM ||
			!toolChangeEqual(&x.Change, &y.Change) ||
			!subagentViewEqual(x.Sub, y.Sub) ||
			!slices.Equal(x.DiffLines, y.DiffLines) ||
			!slices.Equal(x.Images, y.Images) {
			return false
		}
	}
	return true
}

func toolChangeEqual(a, b *toolChangeInfo) bool {
	return a.Path == b.Path && a.Write == b.Write && a.All == b.All &&
		a.Added == b.Added && a.Removed == b.Removed &&
		a.HasBOM == b.HasBOM && a.OnlyNewlineDiff == b.OnlyNewlineDiff &&
		a.Truncated == b.Truncated && a.Omitted == b.Omitted &&
		a.LineCount == b.LineCount && slices.Equal(a.Lines, b.Lines)
}

func subagentViewEqual(a, b *SubagentView) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Key == b.Key && a.SessionID == b.SessionID &&
		a.TurnID == b.TurnID && a.CallID == b.CallID &&
		a.ChildSessionID == b.ChildSessionID && a.Agent == b.Agent &&
		a.Description == b.Description && a.TaskID == b.TaskID &&
		slices.Equal(a.BriefRefs, b.BriefRefs) &&
		a.Model == b.Model && a.Status == b.Status &&
		a.Activity == b.Activity && a.Conclusion == b.Conclusion &&
		a.ConclusionFirst == b.ConclusionFirst &&
		a.Steps == b.Steps && a.ToolCalls == b.ToolCalls &&
		a.Usage == b.Usage &&
		slices.Equal(a.PlanSteps, b.PlanSteps) &&
		a.Error == b.Error && a.RightLabel == b.RightLabel &&
		a.StartedAt.Equal(b.StartedAt) && a.EndedAt.Equal(b.EndedAt) &&
		a.Elapsed == b.Elapsed && a.CanView == b.CanView &&
		a.CanSend == b.CanSend && a.CanSteer == b.CanSteer &&
		a.Async == b.Async && a.SteerNote == b.SteerNote &&
		a.ParentRunning == b.ParentRunning
}

func reportSnapEqual(a, b *reportSnap) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Conclusion == b.Conclusion && a.KeyText == b.KeyText &&
		a.FullText == b.FullText && a.FullOpen == b.FullOpen &&
		slices.Equal(a.Outputs, b.Outputs) &&
		slices.Equal(a.Todos, b.Todos) &&
		slices.Equal(a.RiskLines, b.RiskLines)
}

func compactSnapEqual(a, b *compactSnap) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.State == b.State && a.Title == b.Title && a.Text == b.Text &&
		a.Open == b.Open && a.CanOriginal == b.CanOriginal &&
		a.OriginalCount == b.OriginalCount &&
		slices.Equal(a.Original, b.Original)
}

func foldSnapEqual(a, b *foldSnap) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Section == b.Section && a.Title == b.Title &&
		a.Summary == b.Summary && a.Tone == b.Tone && a.Open == b.Open &&
		slices.Equal(a.Lines, b.Lines)
}

func continueSnapEqual(a, b *continueSnap) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
