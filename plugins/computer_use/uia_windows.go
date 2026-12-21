//go:build windows

package computeruse

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

const uiaScript = `$ErrorActionPreference='Stop'
[Console]::OutputEncoding=[System.Text.UTF8Encoding]::new($false)
$OutputEncoding=[Console]::OutputEncoding
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$max=__MAX__
$walker=[System.Windows.Automation.TreeWalker]::ControlViewWalker
$out=New-Object System.Collections.ArrayList
function Visit($el,$depth,$path) {
  if ($out.Count -ge $max) { return }
  try {
    $c=$el.Current
    $r=$c.BoundingRectangle
    $name=[string]$c.Name
    $aid=[string]$c.AutomationId
    $type=([string]$c.ControlType.ProgrammaticName) -replace '^ControlType\.',''
    if (($name.Length -gt 0 -or $aid.Length -gt 0) -and $r.Width -gt 0 -and $r.Height -gt 0) {
      [void]$out.Add([pscustomobject]@{path=$path;name=$name;type=$type;automationId=$aid;className=[string]$c.ClassName;x=[int]$r.X;y=[int]$r.Y;width=[int]$r.Width;height=[int]$r.Height;enabled=[bool]$c.IsEnabled;offscreen=[bool]$c.IsOffscreen})
    }
  } catch { return }
  if ($depth -ge 5 -or $out.Count -ge $max) { return }
  $child=$walker.GetFirstChild($el)
  $i=0
  while ($child -ne $null -and $out.Count -lt $max) {
    Visit $child ($depth+1) ($path+'.'+$i)
    $child=$walker.GetNextSibling($child)
    $i++
  }
}
Visit ([System.Windows.Automation.AutomationElement]::RootElement) 0 '0'
@{elements=@($out)} | ConvertTo-Json -Depth 5 -Compress
`

func (e *Engine) uiaList(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		MaxElements int `json:"maxElements"`
	}
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("uia.list 参数非法: %w", err)
		}
	}
	if in.MaxElements <= 0 {
		in.MaxElements = 80
	}
	if in.MaxElements > 300 {
		in.MaxElements = 300
	}
	script := strings.Replace(uiaScript, "__MAX__", strconv.Itoa(in.MaxElements), 1)
	encoded := base64.StdEncoding.EncodeToString(utf16Bytes(script))
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA",
		"-ExecutionPolicy", "Bypass", "-EncodedCommand", encoded)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("Windows UI Automation 读取失败: %s", msg)
	}
	raw := bytes.TrimSpace(stdout.Bytes())
	if len(raw) == 0 {
		return nil, errors.New("Windows UI Automation 没有返回元素")
	}
	var check map[string]json.RawMessage
	if err := json.Unmarshal(raw, &check); err != nil {
		return nil, fmt.Errorf("Windows UI Automation 响应非 JSON: %w", err)
	}
	return json.RawMessage(raw), nil
}

func utf16Bytes(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		b[i*2] = byte(v)
		b[i*2+1] = byte(v >> 8)
	}
	return b
}
