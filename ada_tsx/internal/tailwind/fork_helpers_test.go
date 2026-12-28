package tailwind

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Test-only conveniences mirroring the upstream panicking helpers;
// production code is Parse-only.
func Class(classes ...string) s.Attr {
	attr, err := Parse(classes...)
	if err != nil {
		panic(err)
	}
	return attr
}

func (e *Engine) Class(classes ...string) s.Attr {
	attr, err := e.Parse(classes...)
	if err != nil {
		panic(err)
	}
	return attr
}

func Attrs(classes ...string) []s.Attr {
	r := defaultEngine.result(joinForTest(classes))
	if r.err != nil {
		panic(r.err)
	}
	return r.attrs
}

func Animate(classes string) s.Attr {
	attr, err := ParseAnimation(classes)
	if err != nil {
		panic(err)
	}
	return attr
}

func (e *Engine) Animate(classes string) s.Attr {
	attr, err := e.ParseAnimation(classes)
	if err != nil {
		panic(err)
	}
	return attr
}

func Group(el ui.Element, classes ...string) ui.Element {
	out, err := defaultEngine.Group(el, classes...)
	if err != nil {
		panic(err)
	}
	return out
}

func joinForTest(classes []string) string {
	out := ""
	for i, c := range classes {
		if i > 0 {
			out += " "
		}
		out += c
	}
	return out
}

func Style(el ui.Element, classes ...string) ui.Element {
	return el.Style(Class(classes...))
}
