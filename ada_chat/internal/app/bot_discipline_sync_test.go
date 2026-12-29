package app

import (
	"strings"
	"testing"
)

// 批 R 设定同步:无纪律段整段追加、旧版整段替换、已是最新幂等
// 空操作、段外用户自写内容保留、差异要点可预览。
func TestSyncToolDisciplineIdempotent(t *testing.T) {
	old := "你是程序员。先读代码再改。\n\n我的自写约定:提交前先问我。"
	preview := PreviewToolDisciplineSync(old)
	if !preview.Needed || len(preview.Points) == 0 {
		t.Fatalf("无纪律段应需同步且有差异要点: %+v", preview)
	}
	synced := SyncToolDiscipline(old)
	if !strings.Contains(synced, "工具纪律") || !strings.Contains(synced, "investigate") {
		t.Fatalf("同步后应含当前纪律段: %s", synced)
	}
	if !strings.Contains(synced, "我的自写约定:提交前先问我。") {
		t.Fatal("段外自写内容应保留")
	}
	// 幂等:再同步不叠段、文本不变,预览明示无需同步。
	again := SyncToolDiscipline(synced)
	if again != synced {
		t.Fatal("重复同步应幂等")
	}
	if strings.Count(again, disciplineMarkers[0]) != 1 {
		t.Fatal("纪律段不应重复出现")
	}
	if p := PreviewToolDisciplineSync(synced); p.Needed {
		t.Fatalf("已是最新不应需同步: %+v", p)
	}
	// 内置模板出口已带当前纪律:同步为空操作。
	for _, tpl := range BuiltinBotTemplates() {
		if got := SyncToolDiscipline(tpl.Instruction); got != tpl.Instruction {
			t.Fatalf("模板 %s 已带当前纪律,同步不应改动", tpl.Key)
		}
	}
}

// 旧版纪律段(条目更少/文字旧)整段替换为当前版,差异要点指出
// 新增/更新条;段后自写内容保留。
func TestSyncToolDisciplineReplacesOldBlock(t *testing.T) {
	old := "你是 kako。\n\n工具纪律(行为契约,监听会按此核对):\n" +
		"1. 先 plan 后探索:旧说法。\n" +
		"4. 探索超阈值派 subagent:旧说法,没有 investigate。\n\n" +
		"段后自写:不要动这段。"
	preview := PreviewToolDisciplineSync(old)
	if !preview.Needed {
		t.Fatal("旧版纪律应需同步")
	}
	joined := strings.Join(preview.Points, ";")
	if !strings.Contains(joined, "更新第 4 条") || !strings.Contains(joined, "新增第 2 条") {
		t.Fatalf("差异要点应指出更新/新增条: %s", joined)
	}
	synced := SyncToolDiscipline(old)
	if strings.Contains(synced, "旧说法") {
		t.Fatal("旧版纪律文字应被替换")
	}
	if !strings.Contains(synced, "段后自写:不要动这段。") || !strings.Contains(synced, "你是 kako。") {
		t.Fatal("段外内容应保留")
	}
	if SyncToolDiscipline(synced) != synced {
		t.Fatal("替换后应幂等")
	}
	// 空设定同步为纯纪律段。
	if got := SyncToolDiscipline(""); !strings.HasPrefix(got, disciplineMarkers[0]) {
		t.Fatalf("空设定应同步为纪律段: %q", got)
	}
}

// 存量机器人同步过程上限(A):旧纪律段只差 4.1 的过程上限
// 句时,预览应判需同步并点名更新第 4.1 条(子编号不与第 4
// 条互相覆盖),同步后含上限、段外自写保留、重复同步幂等。
func TestSyncToolDisciplineProcessLimitToExistingBot(t *testing.T) {
	limit := "派发前最多 2 个只读工具摸现状,超过即派发;摸不清就把未知写进派发 prompt 让子代理摸,探索本身就是子代理的活,不要在主轮把现状摸透了才派发。"
	oldBlock := strings.Replace(strings.TrimSpace(toolDiscipline), limit, "", 1)
	if oldBlock == strings.TrimSpace(toolDiscipline) {
		t.Fatal("当前纪律段应含过程上限句")
	}
	old := "你是存量机器人。\n\n" + oldBlock + "\n\n段后自写:不要动这段。"
	preview := PreviewToolDisciplineSync(old)
	if !preview.Needed {
		t.Fatalf("缺过程上限的旧纪律段应需同步: %+v", preview)
	}
	if joined := strings.Join(preview.Points, ";"); !strings.Contains(joined, "更新第 4.1 条") {
		t.Fatalf("差异要点应点名更新第 4.1 条: %s", joined)
	}
	synced := SyncToolDiscipline(old)
	if !strings.Contains(synced, limit) {
		t.Fatal("同步后应含派发前过程上限")
	}
	if !strings.Contains(synced, "你是存量机器人。") || !strings.Contains(synced, "段后自写:不要动这段。") {
		t.Fatal("段外自写内容应保留")
	}
	if SyncToolDiscipline(synced) != synced {
		t.Fatal("同步后应幂等")
	}
	if p := PreviewToolDisciplineSync(synced); p.Needed {
		t.Fatalf("已同步不应再需同步: %+v", p)
	}
}
