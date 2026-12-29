package app

// 提问与通知:agent 通过 RPC 扩展 `_ada/ask` / `_ada/notify` 向用户提问或提醒。
//
// 一次可以问多题:桌面用一张表单收齐所有回答,agent 侧按题号取回。
// 与审批的区别:审批是 fail-closed 的门禁(拒绝是安全结果);提问的「用户没答」
// 只是超时/取消,由 agent 侧决定怎么回给模型。

import (
	"fmt"
	"strings"
	"time"
)

// QuestionOption 是问题的一个选项。
type QuestionOption struct {
	ID          string
	Label       string
	Description string
}

// QuestionItem 是一道题;Multiple 表示这题可以勾选多项(单选时点一下即替换)。
type QuestionItem struct {
	ID            string
	Question      string
	Options       []QuestionOption
	AllowFreeText bool
	Multiple      bool
}

// Question 是一次等待用户回答的提问(一题或多题)。
type Question struct {
	BotID   int
	Turn    int
	ID      string
	Items   []QuestionItem
	Timeout time.Duration
	At      time.Time
}

// ItemAnswer 是一道题的回答:选项(单选 OptionID / 多选 OptionIDs)或自由文本。
type ItemAnswer struct {
	ID        string
	OptionID  string
	OptionIDs []string
	Text      string
}

// Notice 是一条单向通知,界面用 toast 展示后丢弃。
type Notice struct {
	ID    string
	BotID int
	Title string
	Text  string
	Level string
	At    time.Time
}

// questionAnswerer 是引擎的可选能力:把回答路由回等待中的 RPC 请求。
// 用可选接口而不是改 BotEngine,避免所有测试替身都被迫实现它。
type questionAnswerer interface {
	Answer(botID int, id string, answers []ItemAnswer) error
}

// BotQuestion 收到一次提问;同一 id 只入队一次。
func (a *App) BotQuestion(botID, turn int, q Question) {
	q.BotID, q.Turn = botID, turn
	if q.ID == "" {
		a.questionSeq++
		q.ID = fmt.Sprintf("ask-%d-%d", botID, a.questionSeq)
	}
	a.questionMu.Lock()
	if a.questionOwner == nil {
		a.questionOwner = map[string]Question{}
	}
	if _, ok := a.questionOwner[q.ID]; ok {
		a.questionMu.Unlock()
		return
	}
	a.questionOwner[q.ID] = q
	a.questionMu.Unlock()

	a.apply(func() {
		// 提问说明 agent 已经跑到需要用户决定的步骤,重试状态到此清掉。
		if m, _ := a.botTurn(botID, turn); m != nil {
			m.clearRetry()
		}
		for _, x := range a.Questions {
			if x.ID == q.ID {
				return
			}
		}
		a.Questions = append(a.Questions, q)
		if len(q.Items) > 0 {
			a.recordRunDecision(botID, turn, "等待回答："+q.Items[0].Question)
			a.recordDecisionInbox(botID, turn, "decision:ask:"+q.ID,
				"需拍板：等待回答", q.Items[0].Question)
			a.WakeMailboxConsumers()
		}
	})
}

// AnswerQuestion 回答一条提问;answers 覆盖所有题目,空列表表示取消。
// 找不到 id 时按「已超时/该轮已结束」宽容处理,不报错。
func (a *App) AnswerQuestion(id string, answers []ItemAnswer) error {
	a.questionMu.Lock()
	q, ok := a.questionOwner[id]
	delete(a.questionOwner, id)
	a.questionMu.Unlock()
	if !ok {
		return nil
	}
	a.resolveInboxKey("decision:ask:" + id)
	verdict := "已回答提问"
	if len(answers) == 0 {
		verdict = "提问已取消"
	}
	a.mailboxDecisionAnswer(q.BotID, q.Turn, "decision:ask:"+id, verdict)
	if len(answers) == 0 {
		a.recordRunDecision(q.BotID, q.Turn, "提问已取消")
	} else {
		a.recordRunDecision(q.BotID, q.Turn, "已回答提问")
	}
	a.apply(func() {
		for i := range a.Questions {
			if a.Questions[i].ID == id {
				a.Questions = append(a.Questions[:i], a.Questions[i+1:]...)
				return
			}
		}
	})
	if a.Engine == nil {
		return fmt.Errorf("机器人进程还没有接上")
	}
	qa, ok := a.Engine.(questionAnswerer)
	if !ok {
		return fmt.Errorf("当前引擎不支持回答提问")
	}
	return qa.Answer(q.BotID, id, answers)
}

// removeQuestions 丢掉属于某一轮的提问;回合结束/失败/停止后用户不必再回答。
func (a *App) removeQuestions(botID, turn int) {
	a.questionMu.Lock()
	for id, q := range a.questionOwner {
		if q.BotID == botID && q.Turn == turn {
			delete(a.questionOwner, id)
		}
	}
	a.questionMu.Unlock()

	kept := a.Questions[:0]
	for _, q := range a.Questions {
		if q.BotID == botID && q.Turn == turn {
			a.resolveInboxKey("decision:ask:" + q.ID)
			continue
		}
		kept = append(kept, q)
	}
	a.Questions = kept
}

// BotNotice 收到一条单向通知,界面用 toast 展示。
func (a *App) BotNotice(botID int, title, text, level string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	a.noticeSeq++
	n := Notice{
		ID: fmt.Sprintf("notice-%d", a.noticeSeq), BotID: botID,
		Title: title, Text: text, Level: level, At: time.Now(),
	}
	a.apply(func() {
		a.Notices = append(a.Notices, n)
		if len(a.Notices) > 8 {
			a.Notices = a.Notices[len(a.Notices)-8:]
		}
	})
}

// DropNotice 丢掉已经展示过的通知。
func (a *App) DropNotice(id string) {
	a.apply(func() {
		kept := a.Notices[:0]
		for _, n := range a.Notices {
			if n.ID != id {
				kept = append(kept, n)
			}
		}
		a.Notices = kept
	})
}
