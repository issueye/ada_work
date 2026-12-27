package uiarc

import (
	"context"

	"github.com/egoist/mygo/ui"
)

type formRequest[Value, Result any] struct {
	value  Value
	result *ui.Signal[*Result]
}

func newRequest[Value, Result any](value Value) *formRequest[Value, Result] {
	return &formRequest[Value, Result]{value: value, result: ui.NewSignal[*Result](nil)}
}

func watchRequest[Value, Result any](source func() *formRequest[Value, Result], work func(context.Context, Value) Result) {
	window := ui.Current()
	ui.Watch(source, func(request, _ *formRequest[Value, Result]) {
		if request == nil {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		ui.OnCleanup(cancel)
		value := request.value
		go func() {
			answer := work(ctx, value)
			window.Post(func() {
				defer cancel()
				if ctx.Err() == nil {
					request.result.Set(&answer)
				}
			})
		}()
	})
}

func NewAsyncField[Value comparable](value *ui.Signal[Value], local func(Value) string, remote func(context.Context, Value) string) *FieldState {
	field := NewField(value, local)
	localError := field.message
	current := ui.NewMemo(func() *formRequest[Value, string] {
		if localError.Get() != "" {
			return nil
		}
		return newRequest[Value, string](value.Get())
	})
	watchRequest(current.Get, remote)
	field.pending = func() bool {
		request := current.Get()
		return request != nil && request.result.Get() == nil
	}
	field.message = ui.NewMemo(func() string {
		request := current.Get()
		if request == nil {
			return localError.Get()
		}
		if message := request.result.Get(); message != nil {
			return *message
		}
		return ""
	})
	return field
}

type SubmitPhase uint8

const (
	SubmitIdle SubmitPhase = iota
	SubmitRunning
	SubmitSucceeded
	SubmitFailed
)

type Submission struct {
	submit func() bool
	cancel func()
	status func() (SubmitPhase, error)
}

func (submission *Submission) Submit() bool { return submission.submit() }
func (submission *Submission) Cancel()      { submission.cancel() }

func (submission *Submission) Phase() SubmitPhase {
	phase, _ := submission.status()
	return phase
}

func (submission *Submission) Err() error {
	_, failure := submission.status()
	return failure
}

func NewSubmission[Value comparable](form *FormState, snapshot func() Value, send func(context.Context, Value) error) *Submission {
	data := ui.NewMemo(snapshot)
	current := ui.NewSignal[*formRequest[Value, error]](nil)
	ui.Watch(data.Get, func(value, _ Value) {
		if request := current.Peek(); request != nil && request.value != value {
			current.Set(nil)
		}
	})
	watchRequest(current.Get, send)
	status := func() (SubmitPhase, error) {
		request := current.Get()
		if request == nil || request.value != data.Get() {
			return SubmitIdle, nil
		}
		result := request.result.Get()
		if result == nil {
			return SubmitRunning, nil
		}
		if *result != nil {
			return SubmitFailed, *result
		}
		return SubmitSucceeded, nil
	}
	return &Submission{
		status: status,
		cancel: func() { current.Set(nil) },
		submit: func() bool {
			if phase, _ := status(); phase == SubmitRunning || !form.Validate() {
				return false
			}
			current.Set(newRequest[Value, error](data.Peek()))
			return true
		},
	}
}
