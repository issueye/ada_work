//go:build !mygo_tsx_prebuilt

package tsx

import (
	"errors"
	"strings"
	"testing"

	"github.com/MoeForge/moejs/engine"
)

func TestTranspileNoJSXPassthrough(t *testing.T) {
	src := "export function add(a: number, b: number): number { return a + b }\n"
	out, err := Transpile(src)
	if err != nil {
		t.Fatal(err)
	}
	if out != src {
		t.Fatalf("expected verbatim passthrough, got:\n%s", out)
	}
}

func TestTranspileGenericsAndComparisonsNotJSX(t *testing.T) {
	src := `
interface Box<T> { value: T }
const list: Array<number> = [1, 2, 3]
const id = <T,>(x: T): T => x
const ext = <T extends { id: number }>(x: T): number => x.id
const cmp = (a: number, b: number) => a < b && b > 0
const re = /<div class="x">/g
const str = "<NotJSX />"
const tpl = ` + "`hello ${id<string>('world')}`" + `
export function check(): boolean {
  return cmp(1, 2) && re.test('<div class="x">') && list.length === 3 && ext({ id: 7 }) === 7 && str.length > 0 && tpl.length > 0
}
`
	out, err := Transpile(src)
	if err != nil {
		t.Fatalf("Transpile failed: %v", err)
	}
	if strings.Contains(out, "__mount") || strings.Contains(out, "__jsx") {
		t.Fatalf("misclassified non-JSX as JSX:\n%s", out)
	}
	cm, err := compileSourceModule("generics.tsx", out, ".ts")
	if err != nil {
		t.Fatalf("compileSourceModule failed: %v\noutput:\n%s", err, out)
	}
	g, err := engine.LinkModules(cm.Code, engine.LinkOptions{})
	if err != nil {
		t.Fatal(err)
	}
	r := engine.NewRealm()
	menv, _, err := r.EvaluateGraph(g)
	if err != nil {
		t.Fatal(err)
	}
	fn, ok := menv.GetBindingValue("check")
	if !ok {
		t.Fatal("check export missing")
	}
	res, err := r.CallObject(fn.AsObject(), engine.Undefined(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsTrue() {
		t.Fatalf("check() = %v, want true", res)
	}
}

func TestTranspilePreservesLineNumbers(t *testing.T) {
	src := strings.Join([]string{
		`import { Column, Text } from "mygo/ui"`,
		`export function App() {`,
		`  return (`,
		`    <Column style={{ gap: 8 }}>`,
		`      <Text>Line 5</Text>`,
		`      <Text>Line 6</Text>`,
		`    </Column>`,
		`  )`,
		`}`,
		`const broken = ;`, // line 10: intentional syntax error
	}, "\n")

	out, err := Transpile(src)
	if err != nil {
		t.Fatalf("Transpile failed: %v", err)
	}
	if got, want := strings.Count(out, "\n"), strings.Count(src, "\n"); got != want {
		t.Fatalf("newline count = %d, want %d\nout:\n%s", got, want, out)
	}
	_, err = compileSourceModule("lines.tsx", out, ".ts")
	var se *SyntaxError
	if !errors.As(err, &se) {
		t.Fatalf("expected *SyntaxError, got %v", err)
	}
	if se.Line != 10 {
		t.Fatalf("SyntaxError line = %d, want 10 (err=%v)\nout:\n%s", se.Line, err, out)
	}
}

func TestTranspileReactiveGettersAndStaticProps(t *testing.T) {
	src := `
const x = (
  <Button
    disabled={count() === 0}
    label="Reset"
    onClick={() => setCount(0)}
    style={{ padding: 12, color: active() ? "accent" : "text" }}
  >
    {/* comment ignored */}
    Reset &amp; Clear
  </Button>
)
`
	out, err := Transpile(src)
	if err != nil {
		t.Fatalf("Transpile failed: %v", err)
	}
	// Dynamic non-event prop -> getter
	if !strings.Contains(out, "get disabled() { return count() === 0 }") {
		t.Errorf("expected reactive getter for disabled, got:\n%s", out)
	}
	// Static prop -> plain data property
	if !strings.Contains(out, `label: "Reset"`) {
		t.Errorf("expected static label prop, got:\n%s", out)
	}
	// Event handler -> NOT getter
	if strings.Contains(out, "get onClick") {
		t.Errorf("event handler must not be wrapped in getter:\n%s", out)
	}
	// Style: padding static, color reactive getter
	if !strings.Contains(out, "padding: 12") || !strings.Contains(out, `get color() { return active() ? "accent" : "text" }`) {
		t.Errorf("expected per-property reactive style, got:\n%s", out)
	}
	// HTML entity decoded & comment stripped
	if !strings.Contains(out, `"Reset & Clear"`) {
		t.Errorf("expected decoded text child, got:\n%s", out)
	}
	if _, err := compileSourceModule("props.tsx", out, ".ts"); err != nil {
		t.Fatalf("compileSourceModule failed: %v\nout:\n%s", err, out)
	}
}

func TestTranspileFragmentsSpreadsAndMemberTags(t *testing.T) {
	src := `
export function View(props: any) {
  return (
    <>
      <UI.Button {...props} disabled />
      <column>
        <text>Hello</text>
      </column>
    </>
  )
}
`
	out, err := Transpile(src)
	if err != nil {
		t.Fatalf("Transpile failed: %v", err)
	}
	if !strings.Contains(out, "__mergeProps(props, { disabled: true })") {
		t.Errorf("expected __mergeProps with boolean shorthand, got:\n%s", out)
	}
	if !strings.Contains(out, `__mount("column"`) || !strings.Contains(out, `__mount("text"`) {
		t.Errorf("expected lowercase intrinsic tags as strings, got:\n%s", out)
	}
	if _, err := compileSourceModule("frag.tsx", out, ".ts"); err != nil {
		t.Fatalf("compileSourceModule failed: %v\nout:\n%s", err, out)
	}
}

func TestTranspileErrors(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"mismatched tag", `const x = <Column></Row>`},
		{"unterminated tag", `const x = <Column><Text>hi</Text>`},
		{"unterminated fragment", `const x = <><Text>hi</Text>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Transpile(tc.src); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
