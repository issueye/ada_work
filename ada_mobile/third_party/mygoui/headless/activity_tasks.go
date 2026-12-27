package headless

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"weak"

	"github.com/Cyenoch/mygostack/fsm"
	"github.com/Cyenoch/mygostack/pace"
	"github.com/egoist/mygo/ui"
)

// TaskStatus represents the lifecycle state of a background Task.
type TaskStatus uint8

const (
	TaskQueued TaskStatus = iota
	TaskRunning
	TaskSucceeded
	TaskFailed
	TaskCanceled
)

// String returns a lowercase label for the task status.
func (s TaskStatus) String() string {
	switch s {
	case TaskQueued:
		return "queued"
	case TaskRunning:
		return "running"
	case TaskSucceeded:
		return "succeeded"
	case TaskFailed:
		return "failed"
	case TaskCanceled:
		return "canceled"
	default:
		return "unknown"
	}
}

// Terminal reports whether the task has settled in a finished state.
func (s TaskStatus) Terminal() bool {
	return s == TaskSucceeded || s == TaskFailed || s == TaskCanceled
}

type taskEvent uint8

const (
	taskEvStart taskEvent = iota + 1
	taskEvSucceed
	taskEvFail
	taskEvCancel
	taskEvRetry
)

var taskFSMDef = mustBuildTaskFSM()

func mustBuildTaskFSM() *fsm.Def[TaskStatus, taskEvent] {
	b := fsm.New[TaskStatus, taskEvent](TaskQueued)
	b.State(TaskQueued).
		On(taskEvStart, TaskRunning).
		On(taskEvCancel, TaskCanceled)
	b.State(TaskRunning).
		On(taskEvSucceed, TaskSucceeded).
		On(taskEvFail, TaskFailed).
		On(taskEvCancel, TaskCanceled)
	b.State(TaskSucceeded)
	b.State(TaskFailed).
		On(taskEvRetry, TaskQueued)
	b.State(TaskCanceled).
		On(taskEvRetry, TaskQueued)
	def, err := b.Build()
	if err != nil {
		panic("headless: invalid task FSM: " + err.Error())
	}
	return def
}

// TaskReporter lets a background task report progress and status messages from
// its worker goroutine. Updates from canceled or superseded attempts are ignored.
type TaskReporter struct {
	post func(func(*Task))
}

// Progress reports normalized progress in [0, 1] (or math.NaN() for indeterminate)
// and an optional status message (ignored when empty).
func (r TaskReporter) Progress(value float64, message string) {
	if r.post != nil {
		r.post(func(t *Task) {
			t.progress.Set(max(0, min(1, value)))
			if message != "" {
				t.message.Set(message)
			}
			t.store.recompute()
		})
	}
}

// Message updates the task's status message without modifying progress.
func (r TaskReporter) Message(message string) {
	if r.post != nil {
		r.post(func(t *Task) { t.message.Set(message) })
	}
}

// TaskSpec describes a background task submitted to a TaskStore.
type TaskSpec struct {
	ID            string
	Group         string
	Title         string
	Description   string
	Indeterminate bool
	// Run executes the task on a background goroutine. It must respect ctx
	// cancellation and must not mutate UI signals directly.
	Run func(ctx context.Context, report TaskReporter) error
	// OnStatus runs on the UI thread whenever the task enters a new state.
	OnStatus func(task *Task, status TaskStatus, err error)
}

// Task tracks a single background job whose lifecycle is governed by mygostack/fsm.
type Task struct {
	ID          string
	Group       string
	Title       string
	Description string

	store    *TaskStore
	spec     TaskSpec
	machine  *fsm.Machine[TaskStatus, taskEvent]
	notice   weak.Pointer[NotificationEntry]
	progress *ui.Signal[float64]
	message  *ui.Signal[string]
	attempt  *ui.Signal[int]
	errText  *ui.Signal[string]
	lastErr  error
	handle   pace.TaskHandle
}

// Status reactively returns the task's current lifecycle status.
func (t *Task) Status() TaskStatus { return t.machine.State().Get() }

// Is reactively reports whether the task is in status (O(1) selector).
func (t *Task) Is(status TaskStatus) bool { return t.machine.Is(status) }

// CanCancel reactively reports whether the task can be canceled.
func (t *Task) CanCancel() bool { return t.machine.Can(taskEvCancel) }

// CanRetry reactively reports whether the task can be retried.
func (t *Task) CanRetry() bool { return t.machine.Can(taskEvRetry) }

// Progress reactively returns normalized progress in [0, 1], or math.NaN() when indeterminate.
func (t *Task) Progress() float64 { return t.progress.Get() }

// Message reactively returns the latest status message from the task.
func (t *Task) Message() string { return t.message.Get() }

// Attempt reactively returns the 1-based attempt number.
func (t *Task) Attempt() int { return t.attempt.Get() }

// ErrText reactively returns the latest failure message, or "" when not failed.
func (t *Task) ErrText() string { return t.errText.Get() }

// Err returns the latest error from the task, if any.
func (t *Task) Err() error { return t.lastErr }

// Only the UI thread checks attempt identity. The queue owns worker cancellation.
type taskRun struct {
	task    *Task
	attempt int
}

func (r taskRun) current() bool {
	return r.task.attempt.Peek() == r.attempt && !r.task.machine.Peek().Terminal()
}

func (t *Task) transition(event taskEvent) {
	if err := t.machine.Send(event); err != nil {
		panic(err)
	}
}

// TaskStoreOptions configures a TaskStore.
type TaskStoreOptions struct {
	// Concurrency bounds how many tasks execute in parallel. Defaults to 2.
	Concurrency int
	// UIContext marshals worker progress and lifecycle transitions onto the UI
	// thread. Defaults to ui.Current() when omitted.
	UIContext *ui.Context
	// Clock optionally supplies a clock for mygostack/pace scheduling.
	Clock pace.Clock
	// Notifications optionally receives completion, failure, and cancellation
	// records. Failed tasks include a Retry action wired back to this store.
	Notifications *NotificationStore
}

// TaskStore coordinates background tasks using mygostack/pace.AsyncQueuer for
// bounded concurrency and mygostack/fsm for per-task state transitions.
// Use the store and tasks on the UI thread. Workers use TaskReporter.
type TaskStore struct {
	uiCtx         *ui.Context
	notifications *NotificationStore
	queue         *pace.AsyncQueuer[taskRun, taskRun]
	seq           int
	closed        bool

	tasks         *ui.Signal[[]*Task]
	activeCount   *ui.Signal[int]
	runningCount  *ui.Signal[int]
	queuedCount   *ui.Signal[int]
	failedCount   *ui.Signal[int]
	finishedCount *ui.Signal[int]
	overall       *ui.Signal[float64]
}

// NewTaskStore creates a background task store bound to the current view's
// cleanup lifecycle.
func NewTaskStore(opts ...TaskStoreOptions) *TaskStore {
	if len(opts) > 1 {
		panic("headless: NewTaskStore takes at most one TaskStoreOptions")
	}
	var opt TaskStoreOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	uiCtx := opt.UIContext
	if uiCtx == nil {
		uiCtx = ui.Current()
	}
	concurrency := opt.Concurrency
	if concurrency <= 0 {
		concurrency = 2
	}

	s := &TaskStore{
		uiCtx:         uiCtx,
		notifications: opt.Notifications,
		tasks:         ui.NewSignalFunc[[]*Task](nil, nil).OwnedWrite(),
		activeCount:   ui.NewSignal(0).OwnedWrite(),
		runningCount:  ui.NewSignal(0).OwnedWrite(),
		queuedCount:   ui.NewSignal(0).OwnedWrite(),
		failedCount:   ui.NewSignal(0).OwnedWrite(),
		finishedCount: ui.NewSignal(0).OwnedWrite(),
		overall:       ui.NewSignal(math.NaN()).OwnedWrite(),
	}
	s.queue = pace.NewAsyncQueuer(s.execute, pace.AsyncQueueOptions[taskRun]{
		Concurrency: concurrency,
		Order:       pace.FIFO,
		UIContext:   uiCtx,
		Clock:       opt.Clock,
		OnSettled:   s.settle,
	})
	ui.OnCleanup(s.Close)
	return s
}

func (s *TaskStore) execute(ctx context.Context, run taskRun) (taskRun, error) {
	if err := ctx.Err(); err != nil {
		return run, err
	}
	t := run.task
	s.uiCtx.Post(func() {
		if run.current() {
			t.message.Set("")
			t.transition(taskEvStart)
			s.recompute()
			s.notifyStatus(t, TaskRunning, nil)
		}
	})
	if t.spec.Run == nil {
		return run, nil
	}
	report := TaskReporter{post: func(update func(*Task)) {
		if ctx.Err() != nil {
			return
		}
		s.uiCtx.Post(func() {
			if run.current() {
				update(t)
			}
		})
	}}
	return run, t.spec.Run(ctx, report)
}

// Cancellation can race a completed worker whose result is already posted.
func (s *TaskStore) settle(run taskRun, err error) {
	if !run.current() {
		return
	}
	t := run.task
	t.finish(err)
	s.recompute()
	s.notifyStatus(t, t.machine.Peek(), err)
}

func (t *Task) finish(err error) {
	t.handle = pace.TaskHandle{}
	t.lastErr = err
	switch {
	case err == nil:
		if !math.IsNaN(t.progress.Peek()) || !t.spec.Indeterminate {
			t.progress.Set(1)
		}
		t.transition(taskEvSucceed)
	case errors.Is(err, context.Canceled):
		t.message.Set("Canceled")
		t.transition(taskEvCancel)
	default:
		t.errText.Set(err.Error())
		t.transition(taskEvFail)
	}
}

func (s *TaskStore) notifyStatus(t *Task, status TaskStatus, err error) {
	if s.notifications != nil && status.Terminal() {
		s.recordNotification(t, status)
	}
	if t.spec.OnStatus != nil {
		t.spec.OnStatus(t, status, err)
	}
}

func (s *TaskStore) recordNotification(t *Task, status TaskStatus) {
	group := t.Group
	if group == "" {
		group = "Tasks"
	}
	n := Notification{
		ID:     "task-" + t.ID,
		Group:  group,
		TaskID: t.ID,
	}
	if previous := t.notice.Value(); previous != nil {
		n.ID = previous.ID
	}
	switch status {
	case TaskSucceeded:
		n.Title = t.Title + " completed"
		n.Description = t.message.Peek()
		n.Tone = NoticeSuccess
	case TaskFailed:
		n.Title = t.Title + " failed"
		n.Description = t.errText.Peek()
		n.Tone = NoticeError
		n.Action = "Retry"
		// History can outlive the task and its view.
		ref, attempt := weak.Make(t), t.attempt.Peek()
		n.OnAction = func() {
			if task := ref.Value(); task != nil && task.attempt.Peek() == attempt && task.store.Find(task.ID) == task {
				task.store.Retry(task.ID)
			}
		}
	case TaskCanceled:
		n.Title = t.Title + " canceled"
		n.Tone = NoticeWarning
	}
	t.notice = weak.Make(s.notifications.add(n, weak.Make(t)))
}

// A notification may remain in history after its task or attempt ends.
func (t *Task) retireRetry() {
	if entry := t.notice.Value(); entry != nil && entry.owner.Value() == t {
		entry.onAction = nil
		entry.action.Set("")
	}
}

func (t *Task) stop() {
	t.retireRetry()
	t.machine.Stop()
}

func (s *TaskStore) recompute() {
	list := s.tasks.Peek()
	active, running, queued, failed, finished := 0, 0, 0, 0, 0
	sum := 0.0
	hasDeterminate := false

	for _, t := range list {
		st := t.machine.Peek()
		switch st {
		case TaskQueued:
			active++
			queued++
		case TaskRunning:
			active++
			running++
		case TaskFailed:
			failed++
			finished++
		case TaskSucceeded, TaskCanceled:
			finished++
		}
		if st == TaskQueued || st == TaskRunning {
			p := t.progress.Peek()
			if !math.IsNaN(p) {
				hasDeterminate = true
				sum += p
			}
		}
	}
	s.activeCount.Set(active)
	s.runningCount.Set(running)
	s.queuedCount.Set(queued)
	s.failedCount.Set(failed)
	s.finishedCount.Set(finished)
	if hasDeterminate {
		s.overall.Set(sum / float64(active))
	} else {
		s.overall.Set(math.NaN())
	}
}

// Tasks reactively returns all tracked tasks, newest first.
func (s *TaskStore) Tasks() []*Task { return s.tasks.Get() }

// ActiveCount reactively returns the number of queued and running tasks.
func (s *TaskStore) ActiveCount() int { return s.activeCount.Get() }

// RunningCount reactively returns the number of running tasks.
func (s *TaskStore) RunningCount() int { return s.runningCount.Get() }

// QueuedCount reactively returns the number of queued tasks.
func (s *TaskStore) QueuedCount() int { return s.queuedCount.Get() }

// FailedCount reactively returns the number of failed tasks.
func (s *TaskStore) FailedCount() int { return s.failedCount.Get() }

// FinishedCount reactively returns the number of settled tasks.
func (s *TaskStore) FinishedCount() int { return s.finishedCount.Get() }

// OverallProgress reactively returns average progress in [0, 1] across active
// tasks, or math.NaN() when no determinate active tasks exist.
func (s *TaskStore) OverallProgress() float64 { return s.overall.Get() }

// Paused reactively reports whether the underlying queue is paused.
func (s *TaskStore) Paused() bool { return s.QueueStatus().Paused }

// QueueStatus reactively returns the underlying mygostack/pace QueueStatus.
func (s *TaskStore) QueueStatus() pace.QueueStatus { return s.queue.Status() }

// Find returns the task with id, or nil if absent.
func (s *TaskStore) Find(id string) *Task {
	for _, t := range s.tasks.Peek() {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// Submit registers and enqueues spec for execution.
func (s *TaskStore) Submit(spec TaskSpec) *Task {
	if s.closed {
		return nil
	}
	if spec.ID == "" {
		for {
			s.seq++
			spec.ID = "task-" + strconv.Itoa(s.seq)
			if s.Find(spec.ID) == nil {
				break
			}
		}
	} else if existing := s.Find(spec.ID); existing != nil {
		return existing
	}
	initProgress := 0.0
	if spec.Indeterminate {
		initProgress = math.NaN()
	}
	t := &Task{
		ID:          spec.ID,
		Group:       spec.Group,
		Title:       spec.Title,
		Description: spec.Description,
		store:       s,
		spec:        spec,
		machine:     fsm.Start(taskFSMDef, fsm.MachineOptions[TaskStatus, taskEvent]{UIContext: s.uiCtx}),

		progress: ui.NewSignal(initProgress).OwnedWrite(),
		message:  ui.NewSignal("Queued").OwnedWrite(),
		attempt:  ui.NewSignal(1).OwnedWrite(),
		errText:  ui.NewSignal("").OwnedWrite(),
	}

	cur := s.tasks.Peek()
	next := make([]*Task, 0, len(cur)+1)
	next = append(next, t)
	next = append(next, cur...)
	s.tasks.Set(next)
	s.enqueue(t)
	return t
}

func (s *TaskStore) enqueue(t *Task) {
	run := taskRun{t, t.attempt.Peek()}
	s.recompute()
	s.notifyStatus(t, TaskQueued, nil)
	// OnStatus can synchronously cancel, retry, remove or close.
	if !run.current() {
		return
	}
	handle, ok := s.queue.Enqueue(run)
	if !ok {
		panic("headless: open unbounded task queue rejected a task")
	}
	t.handle = handle
}

// Cancel cancels a queued or running task and invalidates its active attempt.
func (s *TaskStore) Cancel(id string) bool {
	return s.cancel(s.Find(id))
}

func (s *TaskStore) cancel(t *Task) bool {
	if t == nil || t.machine.Peek().Terminal() {
		return false
	}
	t.handle.Cancel()
	s.settle(taskRun{t, t.attempt.Peek()}, context.Canceled)
	return true
}

// Retry re-queues a failed or canceled task as a new attempt.
func (s *TaskStore) Retry(id string) bool {
	return s.retry(s.Find(id))
}

func (s *TaskStore) retry(t *Task) bool {
	if s.closed || t == nil || t.machine.Send(taskEvRetry) != nil {
		return false
	}

	t.retireRetry()
	t.attempt.Set(t.attempt.Peek() + 1)
	t.lastErr = nil
	t.errText.Set("")
	if t.spec.Indeterminate {
		t.progress.Set(math.NaN())
	} else {
		t.progress.Set(0)
	}
	t.message.Set("Queued")
	s.enqueue(t)
	return true
}

// A status callback can replace a task or start a new attempt synchronously.
// Bind the batch to the eligible attempts before dispatching any callbacks.
func (s *TaskStore) applyBatch(eligible func(TaskStatus) bool, apply func(*Task) bool) int {
	tasks := s.tasks.Peek()
	runs := make([]taskRun, 0, len(tasks))
	for _, t := range tasks {
		if eligible(t.machine.Peek()) {
			runs = append(runs, taskRun{t, t.attempt.Peek()})
		}
	}
	count := 0
	for _, run := range runs {
		if run.task.attempt.Peek() == run.attempt && apply(run.task) {
			count++
		}
	}
	return count
}

// CancelAll cancels queued or running attempts present at the start of the call.
func (s *TaskStore) CancelAll() int {
	return s.applyBatch(func(status TaskStatus) bool { return !status.Terminal() }, s.cancel)
}

// RetryFailed re-queues every failed task and returns how many were retried.
func (s *TaskStore) RetryFailed() int {
	return s.applyBatch(func(status TaskStatus) bool { return status == TaskFailed }, s.retry)
}

// Remove cancels the task if active, stops its state machine, and removes it.
func (s *TaskStore) Remove(id string) bool {
	cur := s.tasks.Peek()
	idx := slices.IndexFunc(cur, func(t *Task) bool { return t.ID == id })
	if idx < 0 {
		return false
	}
	t := cur[idx]
	s.tasks.Set(slices.Delete(slices.Clone(cur), idx, idx+1))
	if t.machine.Peek().Terminal() {
		s.recompute()
	} else {
		t.handle.Cancel()
		s.settle(taskRun{t, t.attempt.Peek()}, context.Canceled)
	}
	t.stop()
	return true
}

// ClearFinished removes all succeeded, failed, and canceled tasks.
func (s *TaskStore) ClearFinished() int {
	cur := s.tasks.Peek()
	next := make([]*Task, 0, len(cur))
	removed := 0
	for _, t := range cur {
		if t.machine.Peek().Terminal() {
			t.stop()
			removed++
			continue
		}
		next = append(next, t)
	}
	if removed > 0 {
		s.tasks.Set(next)
		s.recompute()
	}
	return removed
}

// Pause stops starting new queued tasks until Resume is called.
func (s *TaskStore) Pause() { s.queue.Pause() }

// Resume allows queued tasks to start again.
func (s *TaskStore) Resume() { s.queue.Resume() }

// Close stops the queue and marks active tasks canceled without dispatching
// status callbacks or notifications during view teardown.
func (s *TaskStore) Close() {
	if s.closed {
		return
	}
	s.closed = true
	s.queue.Stop()
	for _, t := range s.tasks.Peek() {
		if !t.machine.Peek().Terminal() {
			t.finish(context.Canceled)
		}
		t.stop()
	}
	s.recompute()
}

// TaskCenterParts groups composable, unstyled parts of a background task center.
type TaskCenterParts struct {
	Root  ui.Element
	Store *TaskStore
}

// TaskCenter creates an unstyled task center region backed by store.
func TaskCenter(store *TaskStore, label string) TaskCenterParts {
	if store == nil {
		panic("headless: TaskCenter requires a non-nil *TaskStore")
	}
	if label == "" {
		label = "Tasks"
	}
	return TaskCenterParts{
		Root:  ui.Column().Role(ui.RoleRegion).Label(label),
		Store: store,
	}
}

// PauseButton returns a button toggling queue pause/resume state.
func (c TaskCenterParts) PauseButton(pauseLabel, resumeLabel string) ui.Element {
	if pauseLabel == "" {
		pauseLabel = "Pause queue"
	}
	if resumeLabel == "" {
		resumeLabel = "Resume queue"
	}
	return Button(func() string {
		if c.Store.Paused() {
			return resumeLabel
		}
		return pauseLabel
	}).OnClick(func() {
		if c.Store.queue.PeekStatus().Paused {
			c.Store.Resume()
		} else {
			c.Store.Pause()
		}
	})
}

// CancelAllButton returns a button canceling all queued and running tasks.
func (c TaskCenterParts) CancelAllButton(label string) ui.Element {
	if label == "" {
		label = "Cancel all"
	}
	return Button(label).
		Disabled(func() bool { return c.Store.ActiveCount() == 0 }).
		OnClick(func() { c.Store.CancelAll() })
}

// RetryFailedButton returns a button retrying all failed tasks.
func (c TaskCenterParts) RetryFailedButton(label string) ui.Element {
	if label == "" {
		label = "Retry failed"
	}
	return Button(label).
		Disabled(func() bool { return c.Store.FailedCount() == 0 }).
		OnClick(func() { c.Store.RetryFailed() })
}

// ClearFinishedButton returns a button removing all settled tasks.
func (c TaskCenterParts) ClearFinishedButton(label string) ui.Element {
	if label == "" {
		label = "Clear finished"
	}
	return Button(label).
		Disabled(func() bool { return c.Store.FinishedCount() == 0 }).
		OnClick(func() { c.Store.ClearFinished() })
}

// OverallProgressBar returns a ProgressParts bound to the store's aggregate active progress.
func (c TaskCenterParts) OverallProgressBar(label string, opts ...ProgressOptions) ProgressParts {
	return taskProgress(c.Store.overall, label, opts)
}

func taskProgress(value ui.Reader[float64], label string, opts []ProgressOptions) ProgressParts {
	o := ProgressOptions{Max: 1}
	if len(opts) > 0 {
		o = opts[0]
		if o.Min == 0 && o.Max == 0 {
			o.Max = 1
		}
	}
	if o.Min == 0 && o.Max == 1 {
		return Progress(value, label, o)
	}
	scaled := ui.NewMemo(func() float64 { return o.Min + value.Get()*(o.Max-o.Min) })
	return Progress(scaled, label, o)
}

// List renders all tasks newest first, keyed by task ID.
func (c TaskCenterParts) List(render func(TaskItemParts)) ui.Element {
	list := ui.Column().Role(ui.RoleList).Label("Task list")
	list.Children(func() {
		ui.For(c.Store.Tasks, func(t *Task) string { return t.ID }, func(t *Task) {
			render(TaskItemParts{
				Root:  ui.Column().Role(ui.RoleListItem).Label(t.Title),
				Task:  t,
				store: c.Store,
			})
		})
	})
	return list
}

// Empty renders its children only when the task store has no tasks.
func (c TaskCenterParts) Empty(render func()) {
	ui.Show(func() bool { return len(c.Store.Tasks()) == 0 }, render)
}

// TaskItemParts groups composable, unstyled parts for one background task row.
type TaskItemParts struct {
	Root  ui.Element
	Task  *Task
	store *TaskStore
}

// ProgressBar reuses headless.Progress bound to this task's normalized progress.
func (item TaskItemParts) ProgressBar(label string, opts ...ProgressOptions) ProgressParts {

	if label == "" {
		label = item.Task.Title
	}
	return taskProgress(item.Task.progress, label, opts)
}

// CancelButton returns a button that cancels the task while it is queued or running.
func (item TaskItemParts) CancelButton(label string) ui.Element {
	if label == "" {
		label = "Cancel " + item.Task.Title
	}
	return Button(label).
		Disabled(func() bool { return !item.Task.CanCancel() }).
		OnClick(func() { item.store.Cancel(item.Task.ID) })
}

// RetryButton returns a button that retries the task after failure or cancellation.
func (item TaskItemParts) RetryButton(label string) ui.Element {
	if label == "" {
		label = "Retry " + item.Task.Title
	}
	return Button(label).
		Disabled(func() bool { return !item.Task.CanRetry() }).
		OnClick(func() { item.store.Retry(item.Task.ID) })
}

// RemoveButton returns a button that removes the task from the list.
func (item TaskItemParts) RemoveButton(label string) ui.Element {
	if label == "" {
		label = "Remove " + item.Task.Title
	}
	return Button(label).OnClick(func() { item.store.Remove(item.Task.ID) })
}
