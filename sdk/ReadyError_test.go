package sdk

import (
	context2 "context"
	"errors"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/absmartly/go-sdk/sdk/future"
	"github.com/absmartly/go-sdk/sdk/internal"
	"github.com/absmartly/go-sdk/sdk/jsonmodels"
)

// Cross-SDK scenario 200: ReadyError returns the error that failed the data
// load, as readyError() does in the JavaScript and Java SDKs.
func TestReadyErrorWithCompletedFailedFuture(t *testing.T) {
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	var loadErr = errors.New("FAILED")
	var failed, done = future.New()
	done(nil, loadErr)

	var context = CreateTestContext(config, failed)
	assertAny(true, context.IsFailed(), t)
	if got := context.ReadyError(); got != loadErr {
		t.Fatalf("ReadyError() = %v, want %v", got, loadErr)
	}
}

func TestReadyErrorWithPendingFailedFuture(t *testing.T) {
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	var loadErr = errors.New("FAILED")
	var pending, done = future.New()

	var context = CreateTestContext(config, pending)
	assertAny(nil, context.ReadyError(), t)
	done(nil, loadErr)
	context.WaitUntilReady()
	assertAny(true, context.IsFailed(), t)
	if got := context.ReadyError(); got != loadErr {
		t.Fatalf("ReadyError() = %v, want %v", got, loadErr)
	}
}

func TestReadyErrorIsNilWhenLoaded(t *testing.T) {
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units

	var context = CreateTestContext(config, dataFutureReady)
	assertAny(false, context.IsFailed(), t)
	assertAny(nil, context.ReadyError(), t)

	var pending = CreateTestContext(config, dataFuture)
	assertAny(nil, pending.ReadyError(), t)
	dataFuture.SetResult(data, nil)
	pending.WaitUntilReady()
	assertAny(false, pending.IsFailed(), t)
	assertAny(nil, pending.ReadyError(), t)
}

// A provider future settled with something other than ContextData fails the
// context with a TypeError; ReadyError returns that error.
func TestReadyErrorReturnsTypeError(t *testing.T) {
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	var wrong, done = future.New()
	done("not context data", nil)

	var context = CreateTestContext(config, wrong)
	assertAny(true, context.IsFailed(), t)
	var typeErr *TypeError
	if !errors.As(context.ReadyError(), &typeErr) {
		t.Fatalf("ReadyError() = %#v, want a *TypeError", context.ReadyError())
	}
}

type readyErrorLogger struct {
	mu   sync.Mutex
	seen []error
}

func (l *readyErrorLogger) HandleEvent(context Context, event EventType, data interface{}) {
	if event == Error {
		l.mu.Lock()
		l.seen = append(l.seen, context.ReadyError())
		l.mu.Unlock()
	}
}

// The Error event's logger, given a copy of the context, already sees the
// error, and copies of the context return it.
func TestReadyErrorSeenByErrorLoggerAndCopies(t *testing.T) {
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	var logger = &readyErrorLogger{}
	config.EventLogger_ = logger
	var loadErr = errors.New("FAILED")
	var pending, done = future.New()

	var context = CreateTestContext(config, pending)
	var copied = *context
	done(nil, loadErr)
	context.WaitUntilReady()

	logger.mu.Lock()
	assertAny([]error{loadErr}, logger.seen, t)
	logger.mu.Unlock()
	if got := copied.ReadyError(); got != loadErr {
		t.Fatalf("copy ReadyError() = %v, want %v", got, loadErr)
	}
}

// ReadyError reads the shared state of a value copy taken
// before or after the failure, an event-logger snapshot, a copy or the
// original whose Clock_ was replaced (state through Assigners_), and a copy of
// a v1.1.1 literal with a shared Assigners_ map.
func TestReadyErrorOnCopiesWithSharedState(t *testing.T) {
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	var loadErr = errors.New("FAILED")
	var pending, done = future.New()
	var context = CreateTestContext(config, pending)
	var before = *context
	var beforeOtherClock = *context
	beforeOtherClock.Clock_ = internal.FixedClock{Millis_: 1}
	done(nil, loadErr)
	context.WaitUntilReady()
	var after = *context
	var afterOtherClock = *context
	afterOtherClock.Clock_ = internal.FixedClock{Millis_: 2}
	var snapshot = context.snapshot()
	var copies = map[string]*Context{
		"original": context, "copy before failure": &before, "copy after failure": &after,
		"copy before failure, Clock_ replaced": &beforeOtherClock,
		"copy after failure, Clock_ replaced":  &afterOtherClock, "snapshot": &snapshot,
	}
	for name, c := range copies {
		if got := c.ReadyError(); got != loadErr {
			t.Errorf("%s: ReadyError() = %v, want %v", name, got, loadErr)
		}
	}
	context.Clock_ = internal.FixedClock{Millis_: 3}
	if got := context.ReadyError(); got != loadErr {
		t.Errorf("original, Clock_ replaced: ReadyError() = %v, want %v", got, loadErr)
	}

	var ready, failed = &atomic.Value{}, &atomic.Value{}
	ready.Store(false)
	failed.Store(false)
	var literal = Context{
		Units_: map[string]string{}, Ready_: ready, Failed_: failed,
		DataLock: &sync.RWMutex{}, ContextLock_: &sync.RWMutex{}, EventLock_: &sync.Mutex{},
		Index_: map[string]ExperimentVariables{}, IndexVariables_: map[interface{}]interface{}{},
		Assigners_: map[interface{}]interface{}{},
	}
	var literalCopy = literal
	literal.SetDataFailed(loadErr)
	if got := literalCopy.ReadyError(); got != loadErr {
		t.Errorf("copy of a literal: ReadyError() = %v, want %v", got, loadErr)
	}
}

// A refresh of a failed context keeps IsFailed and ReadyError. Unlike the
// JavaScript and Java SDKs (cross-SDK scenario 229), Refresh still fetches and
// installs the data on a failed context, as in v1.1.1.
func TestReadyErrorKeptAfterRefreshOfFailedContext(t *testing.T) {
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	var loadErr = errors.New("FAILED")
	var failed, done = future.New()
	done(nil, loadErr)

	var context = CreateTestContext(config, failed)
	setFut(dataFutureRefresh)
	context.Refresh()
	var experiments, err = context.GetExperiments()
	assertAny(nil, err, t)
	if len(experiments) != len(refreshData.Experiments) || len(experiments) == 0 {
		t.Fatalf("after Refresh: experiments %v, want the %d refreshed ones installed", experiments, len(refreshData.Experiments))
	}
	assertAny(true, context.IsFailed(), t)
	if got := context.ReadyError(); got != loadErr {
		t.Fatalf("ReadyError() = %v, want %v", got, loadErr)
	}
}

func TestReadyErrorNilAfterFailedRefreshOfLoadedContext(t *testing.T) {
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	var context = CreateTestContext(config, dataFutureReady)
	var refreshErr = errors.New("REFRESH FAILED")
	var refreshFailed, done = future.New()
	done(nil, refreshErr)
	setFut(refreshFailed)
	if _, err := context.RefreshAsync().Get(context2.Background()); err != refreshErr {
		t.Fatalf("refresh error = %v, want %v", err, refreshErr)
	}
	assertAny(false, context.IsFailed(), t)
	assertAny(nil, context.ReadyError(), t)
}

func TestReadyErrorSurvivesLaterSetDataFailed(t *testing.T) {
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	var initial = errors.New("initial failure")
	var failed, done = future.New()
	done(nil, initial)
	for _, tc := range []struct {
		name string
		load *future.Future
		want error
	}{
		{name: "successful load", load: dataFutureReady},
		{name: "failed load", load: failed, want: initial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ctx = CreateTestContext(config, tc.load)
			ctx.SetDataFailed(errors.New("later failure"))
			assertAny(true, ctx.IsFailed(), t)
			if got := ctx.ReadyError(); got != tc.want {
				t.Fatalf("ReadyError() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReadyErrorKeptWhenRefreshFinishesBeforeFailedLoad(t *testing.T) {
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	var logger = &readyErrorLogger{}
	config.EventLogger_ = logger
	var initial = errors.New("initial provider failed")
	var pending, done = future.New()
	var context = CreateTestContext(config, pending)
	setFut(dataFutureRefresh)
	if _, err := context.RefreshAsync().Get(context2.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if experiments, err := context.GetExperiments(); err != nil || !reflect.DeepEqual(experiments, []string{"exp_test_ab", "exp_test_abc", "exp_test_not_eligible", "exp_test_fullon", "exp_test_new"}) {
		t.Fatalf("after the refresh, experiments = %v, %v; want the refreshed data installed", experiments, err)
	}
	done(nil, initial)
	context.WaitUntilReady()
	assertAny(true, context.IsFailed(), t)
	if got := context.ReadyError(); got != initial {
		t.Fatalf("ReadyError() = %v, want %v", got, initial)
	}
	logger.mu.Lock()
	defer logger.mu.Unlock()
	assertAny([]error{initial}, logger.seen, t)
	context.SetDataFailed(errors.New("later failure"))
	if got := context.ReadyError(); got != initial {
		t.Fatalf("ReadyError() after a later SetDataFailed = %v, want %v", got, initial)
	}
}

func TestReadyErrorNotCreatedBySetDataFailedDuringLoad(t *testing.T) {
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	var pending, done = future.New()
	var ctx = CreateTestContext(config, pending)
	ctx.SetDataFailed(errors.New("manual"))
	assertAny(nil, ctx.ReadyError(), t)
	done(data, nil)
	ctx.WaitUntilReady()
	assertAny(nil, ctx.ReadyError(), t)
}

func TestReadyErrorOnLiteralContext(t *testing.T) {
	var ready, failed = &atomic.Value{}, &atomic.Value{}
	ready.Store(false)
	failed.Store(false)
	var context = Context{
		Units_: map[string]string{}, Ready_: ready, Failed_: failed,
		DataLock: &sync.RWMutex{}, ContextLock_: &sync.RWMutex{}, EventLock_: &sync.Mutex{},
		Index_: map[string]ExperimentVariables{}, IndexVariables_: map[interface{}]interface{}{},
		Data_: jsonmodels.ContextData{},
	}
	assertAny(nil, context.ReadyError(), t)
	var loadErr = errors.New("FAILED")
	context.SetDataFailed(loadErr)
	assertAny(true, context.IsFailed(), t)
	if got := context.ReadyError(); got != loadErr {
		t.Fatalf("ReadyError() = %v, want %v", got, loadErr)
	}
	context.SetDataFailed(errors.New("second failure"))
	if got := context.ReadyError(); got != loadErr {
		t.Fatalf("ReadyError() after a second SetDataFailed = %v, want %v", got, loadErr)
	}
}

// A reader that sees IsFailed sees the error too: SetDataFailed stores it
// first. This is a probabilistic guard, not a pin: with the store moved after
// Failed_ it fails in only some runs, how many depending on the machine and
// its load, and it needs a second CPU for the reader to run on.
func TestReadyErrorSetBeforeFailed(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("needs GOMAXPROCS >= 2 for the reader to race the store")
	}
	var loadErr = errors.New("FAILED")
	for i := 0; i < 200; i++ {
		setUp()
		var config = CreateDefaultContextConfig()
		config.Units_ = units
		var pending, done = future.New()
		var context = CreateTestContext(config, pending)
		var stop = make(chan struct{})
		var bad = make(chan struct{}, 1)
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if context.IsFailed() && context.ReadyError() == nil {
					bad <- struct{}{}
					return
				}
			}
		}()
		done(nil, loadErr)
		context.WaitUntilReady()
		close(stop)
		select {
		case <-bad:
			t.Fatal("IsFailed() was true while ReadyError() was nil")
		default:
		}
	}
}
