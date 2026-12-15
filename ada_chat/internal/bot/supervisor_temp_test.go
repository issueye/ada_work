package bot

import (
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestBaseEnvWorkspaceTempRule 守住每个机器人都收到的临时文件规则和默认临时路径：
// 机器人自己的环境变量不能把 TEMP/TMP/TMPDIR 改到工作区 .ada_tmp 之外。
func TestBaseEnvWorkspaceTempRule(t *testing.T) {
	a := &app.App{Prefs: app.Prefs{AgentPreset: "preset.json"}}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	b := &app.Bot{
		Name: "测试", Workspace: ws, Instruction: "按步骤来",
		Env: map[string]string{
			"TEMP": `C:\outside`, "TMP": `/elsewhere`, "TMPDIR": `/elsewhere2`,
			"temp": `C:\lowercase`,
		},
	}
	env := sup.baseEnv(b)
	want := filepath.Join(ws, ".ada_tmp")
	for _, key := range []string{"TEMP", "TMP", "TMPDIR"} {
		if got := envValue(env, key); got != want {
			t.Fatalf("%s=%q, want %q", key, got, want)
		}
	}
	instruction := envValue(env, EnvInstruction)
	for _, part := range []string{"按步骤来", "临时文件规则", ".ada_tmp", "/tmp/", "不得写到"} {
		if !strings.Contains(instruction, part) {
			t.Fatalf("系统提示缺少 %q:\n%s", part, instruction)
		}
	}
}

// TestBaseEnvTaskTempDir 守住 copy 任务：临时目录跟着任务副本走，不能回写基准项目。
func TestBaseEnvTaskTempDir(t *testing.T) {
	a := &app.App{Prefs: app.Prefs{AgentPreset: "preset.json"}}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	taskWS := filepath.Join(ws, "copy")
	b := &app.Bot{Name: "测试", Workspace: ws}
	clone := *b
	clone.TaskWorkspace = taskWS
	env := sup.baseEnv(&clone)
	want := filepath.Join(taskWS, ".ada_tmp")
	for _, key := range []string{"TEMP", "TMP", "TMPDIR"} {
		if got := envValue(env, key); got != want {
			t.Fatalf("copy 任务 %s=%q, want %q", key, got, want)
		}
	}
	if !strings.Contains(envValue(env, EnvInstruction), want) {
		t.Fatalf("copy 任务的规则应给出副本临时目录:\n%s", envValue(env, EnvInstruction))
	}
}
