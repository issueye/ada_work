package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

func TestPetWindowPositionRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	restore := app.SetConfigPath(path)
	t.Cleanup(restore)

	st := &app.App{}
	a := &trayApp{state: st}
	a.persistPetPosition(321, 243)
	if !st.Prefs.PetWindowMoved || st.Prefs.PetWindowX != 321 || st.Prefs.PetWindowY != 243 {
		t.Fatalf("位置未写入偏好: %+v", st.Prefs)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got app.Prefs
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !got.PetWindowMoved || got.PetWindowX != 321 || got.PetWindowY != 243 {
		t.Fatalf("位置未落盘: %+v", got)
	}
	restored := &trayApp{state: &app.App{Prefs: got}}
	restored.loadPetPosition()
	if !restored.petMoved || restored.petX != 321 || restored.petY != 243 {
		t.Fatalf("启动恢复位置失败: moved=%v x=%d y=%d", restored.petMoved, restored.petX, restored.petY)
	}
}
