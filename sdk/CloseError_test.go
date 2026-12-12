package sdk

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/absmartly/go-sdk/sdk/future"
	"github.com/absmartly/go-sdk/sdk/internal"
	"github.com/absmartly/go-sdk/sdk/jsonmodels"
)

// settleWhenCalled settles the publisher's call i with err once it is made.
func settleWhenCalled(t *testing.T, publisher *heldPublisher, i int, err error) chan struct{} {
	var settled = make(chan struct{})
	go func() {
		defer close(settled)
		if publisher.awaitCall(t, i, 5*time.Second) {
			publisher.settle(t, i, err)
		}
	}()
	return settled
}

// boundedClose runs close and fails the test when it does not return in
// five seconds, so a hung close fails instead of blocking the suite.
func boundedClose(t *testing.T, close func() error) error {
	t.Helper()
	var result = make(chan error, 1)
	go func() { result <- close() }()
	select {
	case err := <-result:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("close did not return")
		return nil
	}
}

func closeErrorEvents(logger *MockEventLogger) []error {
	var errs []error
	for _, e := range logger.GetEvents() {
		if e.EventType == Error {
			errs = append(errs, e.Data.(error))
		}
	}
	return errs
}

func closeEvents(logger *MockEventLogger) int {
	var n = 0
	for _, e := range logger.GetEvents() {
		if e.EventType == Close {
			n++
		}
	}
	return n
}

func TestCloseWithErrorReturnsFailedFinalPublishAndRetries(t *testing.T) {
	var publisher = &heldPublisher{}
	var logger = &MockEventLogger{}
	var ctx = createHeldPublisherContext(t, publisher, logger)
	assertAny(nil, ctx.Track("goal1", nil), t)

	var publishFailed = errors.New("Publish failed")
	var settled = settleWhenCalled(t, publisher, 0, publishFailed)
	var err = boundedClose(t, ctx.CloseWithError)
	<-settled
	if !errors.Is(err, publishFailed) {
		t.Fatalf("CloseWithError returned %v, want %v", err, publishFailed)
	}
	var errs = closeErrorEvents(logger)
	if len(errs) != 1 || errs[0] != publishFailed {
		t.Fatalf("Error events %v, want [%v]", errs, publishFailed)
	}
	assertAny(0, closeEvents(logger), t)
	assertAny(false, ctx.IsClosed(), t)
	assertAny(false, ctx.IsClosing(), t)
	assertAny(int32(1), ctx.GetPendingCount(), t)

	settled = settleWhenCalled(t, publisher, 1, nil)
	assertAny(nil, boundedClose(t, ctx.CloseWithError), t)
	<-settled
	assertAny(true, ctx.IsClosed(), t)
	assertAny(int32(0), ctx.GetPendingCount(), t)
	assertAny(1, closeEvents(logger), t)
	assertAny(goalNames(publisher.event(t, 0).Goals), goalNames(publisher.event(t, 1).Goals), t)
	assertAny([]string{"goal1"}, goalNames(publisher.event(t, 1).Goals), t)

	assertAny(nil, boundedClose(t, ctx.CloseWithError), t)
	assertAny(2, publisher.calls(), t)
}

func TestCloseLogsFailedFinalPublishAndKeepsEventsForRetry(t *testing.T) {
	var publisher = &heldPublisher{}
	var logger = &MockEventLogger{}
	var ctx = createHeldPublisherContext(t, publisher, logger)
	assertAny(nil, ctx.Track("goal1", nil), t)

	var publishFailed = errors.New("Publish failed")
	var settled = settleWhenCalled(t, publisher, 0, publishFailed)
	boundedClose(t, func() error { ctx.Close(); return nil })
	<-settled
	var errs = closeErrorEvents(logger)
	if len(errs) != 1 || errs[0] != publishFailed {
		t.Fatalf("Close returned before logging the failure as an Error event: %v", errs)
	}
	assertAny(0, closeEvents(logger), t)
	assertAny(false, ctx.IsClosed(), t)
	assertAny(int32(1), ctx.GetPendingCount(), t)

	settled = settleWhenCalled(t, publisher, 1, nil)
	boundedClose(t, func() error { ctx.Close(); return nil })
	<-settled
	assertAny(true, ctx.IsClosed(), t)
	assertAny(int32(0), ctx.GetPendingCount(), t)
	assertAny([]string{"goal1"}, goalNames(publisher.event(t, 1).Goals), t)
}

func TestCloseAsyncSettlesWithFailedFinalPublish(t *testing.T) {
	var publisher = &heldPublisher{}
	var logger = &MockEventLogger{}
	var ctx = createHeldPublisherContext(t, publisher, logger)
	assertAny(nil, ctx.Track("goal1", nil), t)

	closing, err := ctx.CloseAsync()
	assertAny(nil, err, t)
	var publishFailed = errors.New("Publish failed")
	publisher.settle(t, 0, publishFailed)
	if got := getWithTimeout(t, closing); !errors.Is(got, publishFailed) {
		t.Fatalf("CloseAsync future settled with %v, want %v", got, publishFailed)
	}
	assertAny(false, ctx.IsClosed(), t)
	assertAny(int32(1), ctx.GetPendingCount(), t)

	var settled = settleWhenCalled(t, publisher, 1, nil)
	assertAny(nil, ctx.Publish(), t)
	<-settled
	assertAny(int32(0), ctx.GetPendingCount(), t)
	assertAny([]string{"goal1"}, goalNames(publisher.event(t, 1).Goals), t)
	assertAny(nil, boundedClose(t, ctx.CloseWithError), t)
	assertAny(true, ctx.IsClosed(), t)
	assertAny(2, publisher.calls(), t)
}

func TestCloseWithErrorSucceedsWithNothingQueued(t *testing.T) {
	var publisher = &heldPublisher{}
	var logger = &MockEventLogger{}
	var ctx = createHeldPublisherContext(t, publisher, logger)
	assertAny(nil, boundedClose(t, ctx.CloseWithError), t)
	assertAny(true, ctx.IsClosed(), t)
	assertAny(0, publisher.calls(), t)
	assertAny(0, len(closeErrorEvents(logger)), t)
	assertAny(1, closeEvents(logger), t)
}

type closeWithErrorLogger struct {
	ctx  *Context
	err  chan error
	done bool
}

func (l *closeWithErrorLogger) HandleEvent(_ Context, event EventType, _ interface{}) {
	if event == Goal && !l.done {
		l.done = true
		l.err <- l.ctx.CloseWithError()
	}
}

func TestCloseWithErrorFromLoggerReturnsFailure(t *testing.T) {
	var publisher = &heldPublisher{}
	var logger = &closeWithErrorLogger{err: make(chan error, 1)}
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	config.PublishDelay_ = -1
	config.RefreshInterval_ = 0
	config.EventLogger_ = logger
	var ctx = createTrackedContext(clock, config, dataFutureReady, dataProvider, publisher, logger, variableParser, audienceMatcher)
	logger.ctx = ctx

	var publishFailed = errors.New("Publish failed")
	var settled = settleWhenCalled(t, publisher, 0, publishFailed)
	go func() { _ = ctx.Track("goal1", nil) }()
	select {
	case err := <-logger.err:
		if !errors.Is(err, publishFailed) {
			t.Fatalf("CloseWithError from a logger returned %v, want %v", err, publishFailed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CloseWithError from a logger hung")
	}
	<-settled
	assertAny(false, ctx.IsClosed(), t)
	assertAny(int32(1), ctx.GetPendingCount(), t)
}

// failedPublisher returns a future that has already failed, so the publish
// settles inside the close's own flush.
type failedPublisher struct {
	err   error
	calls int32
}

func (p *failedPublisher) Publish(context Context, event jsonmodels.PublishEvent) *future.Future {
	atomic.AddInt32(&p.calls, 1)
	var result, done = future.New()
	done(nil, p.err)
	return result
}

func TestCloseWithErrorReturnsErrorOfPublisherThatFailsImmediately(t *testing.T) {
	var publishFailed = errors.New("Publish failed")
	var publisher = &failedPublisher{err: publishFailed}
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	config.PublishDelay_ = -1
	config.RefreshInterval_ = 0
	var ctx = createTrackedContext(clock, config, dataFutureReady, dataProvider, publisher, nil, variableParser, audienceMatcher)
	assertAny(nil, ctx.Track("goal1", nil), t)

	if err := boundedClose(t, ctx.CloseWithError); !errors.Is(err, publishFailed) {
		t.Fatalf("CloseWithError returned %v, want %v", err, publishFailed)
	}
	closing, err := ctx.CloseAsync()
	assertAny(nil, err, t)
	if got := getWithTimeout(t, closing); !errors.Is(got, publishFailed) {
		t.Fatalf("CloseAsync future settled with %v, want %v", got, publishFailed)
	}
	finalized, err := ctx.FinalizeAsync()
	assertAny(nil, err, t)
	if got := getWithTimeout(t, finalized); !errors.Is(got, publishFailed) {
		t.Fatalf("FinalizeAsync future settled with %v, want %v", got, publishFailed)
	}
	assertAny(int32(3), atomic.LoadInt32(&publisher.calls), t)
	assertAny(false, ctx.IsClosed(), t)
	assertAny(int32(1), ctx.GetPendingCount(), t)
}

func TestCloseWithErrorReturnsLatestImmediateFailure(t *testing.T) {
	var first = errors.New("first publish failed")
	var second = errors.New("second publish failed")
	var publisher = &failedPublisher{err: first}
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	config.PublishDelay_ = -1
	config.RefreshInterval_ = 0
	var ctx = createTrackedContext(clock, config, dataFutureReady, dataProvider, publisher, nil, variableParser, audienceMatcher)
	assertAny(nil, ctx.Track("goal1", nil), t)

	if err := ctx.Publish(); !errors.Is(err, first) {
		t.Fatalf("Publish returned %v, want %v", err, first)
	}
	publisher.err = second
	if err := boundedClose(t, ctx.CloseWithError); !errors.Is(err, second) {
		t.Fatalf("CloseWithError returned %v, want %v", err, second)
	}
	publisher.err = nil
	assertAny(nil, boundedClose(t, ctx.CloseWithError), t)
	assertAny(true, ctx.IsClosed(), t)
	assertAny(int32(0), ctx.GetPendingCount(), t)
	assertAny(int32(3), atomic.LoadInt32(&publisher.calls), t)
}

var failureOrders = [][2]int{{0, 1}, {1, 0}}

func TestCloseReturnsFirstObservedFailureOfPublishesInFlight(t *testing.T) {
	for _, order := range failureOrders {
		var errs = [2]error{errors.New("call 0 failed"), errors.New("call 1 failed")}
		var publisher = &heldPublisher{}
		var ctx = createHeldPublisherContext(t, publisher, nil)

		assertAny(nil, ctx.Track("goal1", nil), t)
		_, err := ctx.PublishAsync()
		assertAny(nil, err, t)
		assertAny(nil, ctx.Track("goal2", nil), t)
		_, err = ctx.PublishAsync()
		assertAny(nil, err, t)

		closing, err := ctx.CloseAsync()
		assertAny(nil, err, t)
		assertAny(2, publisher.calls(), t)
		publisher.settle(t, order[0], errs[order[0]])
		if closing.Ready() {
			t.Fatalf("order %v: close settled before every publish in flight", order)
		}
		publisher.settle(t, order[1], errs[order[1]])
		if got := getWithTimeout(t, closing); !errors.Is(got, errs[order[0]]) {
			t.Fatalf("order %v: CloseAsync future settled with %v, want %v", order, got, errs[order[0]])
		}
		assertAny(false, ctx.IsClosed(), t)
		assertAny(int32(2), ctx.GetPendingCount(), t)
	}
}

// scriptedPublisher holds the calls listed in held and fails every other
// call immediately with err.
type scriptedPublisher struct {
	heldPublisher
	held map[int]bool
	err  error
}

func (p *scriptedPublisher) Publish(context Context, event jsonmodels.PublishEvent) *future.Future {
	p.mu.Lock()
	var call = len(p.events)
	p.mu.Unlock()
	var result = p.heldPublisher.Publish(context, event)
	if !p.held[call] {
		p.mu.Lock()
		var done = p.settles[call]
		p.mu.Unlock()
		done(nil, p.err)
	}
	return result
}

func TestCloseReturnsItsOwnImmediateFailureOverLaterInFlightFailure(t *testing.T) {
	var earlier = errors.New("earlier publish failed")
	var own = errors.New("close publish failed")
	var publisher = &scriptedPublisher{held: map[int]bool{0: true}, err: own}
	setUp()
	var config = CreateDefaultContextConfig()
	config.Units_ = units
	config.PublishDelay_ = -1
	config.RefreshInterval_ = 0
	var ctx = createTrackedContext(clock, config, dataFutureReady, dataProvider, publisher, nil, variableParser, audienceMatcher)

	assertAny(nil, ctx.Track("goal1", nil), t)
	published, err := ctx.PublishAsync()
	assertAny(nil, err, t)
	assertAny(nil, ctx.Track("goal2", nil), t)

	closing, err := ctx.CloseAsync()
	assertAny(nil, err, t)
	assertAny(2, publisher.calls(), t)
	if closing.Ready() {
		t.Fatal("close settled before the publish in flight")
	}
	publisher.settle(t, 0, earlier)
	assertAny(earlier, getWithTimeout(t, published), t)
	if got := getWithTimeout(t, closing); !errors.Is(got, own) {
		t.Fatalf("CloseAsync future settled with %v, want %v", got, own)
	}
	assertAny(false, ctx.IsClosed(), t)
	assertAny(int32(2), ctx.GetPendingCount(), t)
}

// failFirstThenPublisher holds its first call. On its second call it fails
// the first, which puts its batch back after the close has emptied the queue,
// and then succeeds.
type failFirstThenPublisher struct {
	heldPublisher
	err error
}

func (p *failFirstThenPublisher) Publish(context Context, event jsonmodels.PublishEvent) *future.Future {
	var result = p.heldPublisher.Publish(context, event)
	p.mu.Lock()
	var call = len(p.events) - 1
	var settles = p.settles
	p.mu.Unlock()
	if call == 1 {
		settles[0](nil, p.err)
		settles[1](nil, nil)
	}
	return result
}

func TestCloseReturnsErrorOfBatchPutBackAfterItsOwnPublish(t *testing.T) {
	var earlier = errors.New("earlier publish failed")
	var publisher = &failFirstThenPublisher{err: earlier}
	var ctx = createHeldPublisherContext(t, &publisher.heldPublisher, nil)
	ctx.EventHandler_ = publisher

	assertAny(nil, ctx.Track("goal1", nil), t)
	_, err := ctx.PublishAsync()
	assertAny(nil, err, t)
	assertAny(nil, ctx.Track("goal2", nil), t)

	closing, err := ctx.CloseAsync()
	assertAny(nil, err, t)
	assertAny(2, publisher.calls(), t)
	if got := getWithTimeout(t, closing); !errors.Is(got, earlier) {
		t.Fatalf("CloseAsync future settled with %v, want %v", got, earlier)
	}
	assertAny(false, ctx.IsClosed(), t)
	assertAny(int32(1), ctx.GetPendingCount(), t)
}

func TestCloseWithSuccessfulOwnPublishReturnsFirstObservedFailure(t *testing.T) {
	for _, order := range failureOrders {
		var errs = [2]error{errors.New("call 0 failed"), errors.New("call 1 failed")}
		var publisher = &heldPublisher{}
		var ctx = createHeldPublisherContext(t, publisher, nil)

		assertAny(nil, ctx.Track("goal1", nil), t)
		_, err := ctx.PublishAsync()
		assertAny(nil, err, t)
		assertAny(nil, ctx.Track("goal2", nil), t)
		_, err = ctx.PublishAsync()
		assertAny(nil, err, t)
		assertAny(nil, ctx.Track("goal3", nil), t)

		closing, err := ctx.CloseAsync()
		assertAny(nil, err, t)
		assertAny(3, publisher.calls(), t)
		publisher.settle(t, 2, nil)
		publisher.settle(t, order[0], errs[order[0]])
		publisher.settle(t, order[1], errs[order[1]])
		if got := getWithTimeout(t, closing); !errors.Is(got, errs[order[0]]) {
			t.Fatalf("order %v: CloseAsync future settled with %v, want %v", order, got, errs[order[0]])
		}
		assertAny(false, ctx.IsClosed(), t)
		assertAny(int32(2), ctx.GetPendingCount(), t)
	}
}

// A failed publish of a context whose Clock_ was replaced requeues its batch
// without taking ContextLock_, which a snapshot holds while it waits for
// EventLock_.
func TestFailedPublishWithReplacedClockRequeuesWithoutContextLock(t *testing.T) {
	var publisher = &heldPublisher{}
	var ctx = createHeldPublisherContext(t, publisher, nil)
	ctx.Clock_ = internal.FixedClock{Millis_: 1620000000000}
	assertAny(nil, ctx.Track("goal1", nil), t)
	closing, err := ctx.CloseAsync()
	assertAny(nil, err, t)

	var publishFailed = errors.New("Publish failed")
	var requeued = make(chan struct{})
	ctx.ContextLock_.RLock()
	go func() {
		publisher.settle(t, 0, publishFailed)
		close(requeued)
	}()
	select {
	case <-requeued:
		ctx.ContextLock_.RUnlock()
	case <-time.After(2 * time.Second):
		ctx.ContextLock_.RUnlock()
		t.Fatal("failed publish waited for ContextLock_ to requeue its batch")
	}
	if got := getWithTimeout(t, closing); !errors.Is(got, publishFailed) {
		t.Fatalf("CloseAsync future settled with %v, want %v", got, publishFailed)
	}
	assertAny(int32(1), ctx.GetPendingCount(), t)
	assertAny(false, ctx.IsClosed(), t)
}

// dispatchHookPublisher holds every call; onCall runs while call i is being
// dispatched, before Publish returns its future.
type dispatchHookPublisher struct {
	heldPublisher
	onCall map[int]func(p *dispatchHookPublisher)
}

func (p *dispatchHookPublisher) Publish(context Context, event jsonmodels.PublishEvent) *future.Future {
	var result = p.heldPublisher.Publish(context, event)
	p.mu.Lock()
	var call = len(p.events) - 1
	p.mu.Unlock()
	if hook := p.onCall[call]; hook != nil {
		hook(p)
	}
	return result
}

func (p *dispatchHookPublisher) fail(i int, err error) {
	p.mu.Lock()
	var done = p.settles[i]
	p.mu.Unlock()
	done(nil, err)
}

func startTwoPublishesInFlight(t *testing.T, publisher *dispatchHookPublisher) *Context {
	var ctx = createHeldPublisherContext(t, &publisher.heldPublisher, nil)
	ctx.EventHandler_ = publisher
	assertAny(nil, ctx.Track("goal1", nil), t)
	_, err := ctx.PublishAsync()
	assertAny(nil, err, t)
	assertAny(nil, ctx.Track("goal2", nil), t)
	_, err = ctx.PublishAsync()
	assertAny(nil, err, t)
	assertAny(nil, ctx.Track("goal3", nil), t)
	return ctx
}

func TestCloseReturnsFirstFailureDuringItsOwnFlush(t *testing.T) {
	for _, order := range failureOrders {
		var errs = [2]error{errors.New("call 0 failed"), errors.New("call 1 failed")}
		var publisher = &dispatchHookPublisher{}
		var order = order
		publisher.onCall = map[int]func(p *dispatchHookPublisher){2: func(p *dispatchHookPublisher) {
			p.fail(order[0], errs[order[0]])
			p.fail(order[1], errs[order[1]])
		}}
		var ctx = startTwoPublishesInFlight(t, publisher)

		closing, err := ctx.CloseAsync()
		assertAny(nil, err, t)
		assertAny(3, publisher.calls(), t)
		publisher.settle(t, 2, nil)
		if got := getWithTimeout(t, closing); !errors.Is(got, errs[order[0]]) {
			t.Fatalf("order %v: CloseAsync future settled with %v, want %v", order, got, errs[order[0]])
		}
		assertAny(false, ctx.IsClosed(), t)
		assertAny(int32(2), ctx.GetPendingCount(), t)
	}
}

func TestCloseReturnsFailureDuringItsOwnFlushOverALaterOne(t *testing.T) {
	var first = errors.New("call 0 failed")
	var later = errors.New("call 1 failed")
	var publisher = &dispatchHookPublisher{}
	publisher.onCall = map[int]func(p *dispatchHookPublisher){2: func(p *dispatchHookPublisher) {
		p.fail(0, first)
	}}
	var ctx = startTwoPublishesInFlight(t, publisher)

	closing, err := ctx.CloseAsync()
	assertAny(nil, err, t)
	publisher.settle(t, 1, later)
	publisher.settle(t, 2, nil)
	if got := getWithTimeout(t, closing); !errors.Is(got, first) {
		t.Fatalf("CloseAsync future settled with %v, want %v", got, first)
	}
	assertAny(false, ctx.IsClosed(), t)
	assertAny(int32(2), ctx.GetPendingCount(), t)
}

func TestCloseReturnsItsOwnLaterFailureOverAnEarlierInFlightFailure(t *testing.T) {
	var earlier = errors.New("in-flight publish failed")
	var own = errors.New("close publish failed")
	var publisher = &heldPublisher{}
	var ctx = createHeldPublisherContext(t, publisher, nil)
	assertAny(nil, ctx.Track("goal1", nil), t)
	_, err := ctx.PublishAsync()
	assertAny(nil, err, t)
	assertAny(nil, ctx.Track("goal2", nil), t)

	closing, err := ctx.CloseAsync()
	assertAny(nil, err, t)
	assertAny(2, publisher.calls(), t)
	publisher.settle(t, 0, earlier)
	publisher.settle(t, 1, own)
	if got := getWithTimeout(t, closing); !errors.Is(got, own) {
		t.Fatalf("CloseAsync future settled with %v, want %v", got, own)
	}
	assertAny(false, ctx.IsClosed(), t)
	assertAny(int32(2), ctx.GetPendingCount(), t)
}

// A publish that fails after the close starts but before it takes the queue
// puts its batch back where the close's own publish resends it. When that
// resend succeeds, nothing was lost, so the close seals and returns nil, as
// in v1.4.0. The Error event still reports the earlier failure.
func TestCloseSealsWhenItsOwnPublishResendsAFailedBatch(t *testing.T) {
	var earlier = errors.New("earlier publish failed")
	var publisher = &heldPublisher{}
	var logger = &MockEventLogger{}
	var ctx = createHeldPublisherContext(t, publisher, logger)
	assertAny(nil, ctx.Track("goal1", nil), t)
	_, err := ctx.PublishAsync()
	assertAny(nil, err, t)

	ctx.TimeoutLock_.Lock()
	var closing = make(chan error, 1)
	go func() { closing <- ctx.CloseWithError() }()
	var deadline = time.Now().Add(5 * time.Second)
	for !ctx.IsClosing() {
		if time.Now().After(deadline) {
			ctx.TimeoutLock_.Unlock()
			t.Fatal("close did not start")
		}
		time.Sleep(time.Millisecond)
	}
	publisher.settle(t, 0, earlier)
	assertAny(int32(1), ctx.GetPendingCount(), t)
	ctx.TimeoutLock_.Unlock()

	var settled = settleWhenCalled(t, publisher, 1, nil)
	select {
	case err := <-closing:
		assertAny(nil, err, t)
	case <-time.After(5 * time.Second):
		t.Fatal("CloseWithError did not return")
	}
	<-settled
	assertAny(true, ctx.IsClosed(), t)
	assertAny(int32(0), ctx.GetPendingCount(), t)
	assertAny([]string{"goal1"}, goalNames(publisher.event(t, 1).Goals), t)
	var errs = closeErrorEvents(logger)
	if len(errs) != 1 || errs[0] != earlier {
		t.Fatalf("Error events %v, want [%v]", errs, earlier)
	}
}

// A publish that failed and put its batch back before the close took the
// queue, but had not yet left the publishes in flight, is waited for by the
// close: its error is not the close's when the close resends the batch
// successfully.
func TestCloseSealsWhenAFailedBatchIsResentBeforeItsPublishSettles(t *testing.T) {
	var earlier = errors.New("earlier publish failed")
	var publisher = &heldPublisher{}
	var ctx = createHeldPublisherContext(t, publisher, &MockEventLogger{})
	assertAny(nil, ctx.Track("goal1", nil), t)
	// Simulates the gap in flush's callback between requeueEvents, which put
	// the earlier batch back (here, goal1 still queued), and removeInflight:
	// its future is still in flight when the close takes its snapshot.
	var st = ctx.state()
	var earlierSettled, settleEarlier = future.New()
	st.addInflight(earlierSettled)

	var closing = make(chan error, 1)
	go func() { closing <- ctx.CloseWithError() }()
	if !publisher.awaitCall(t, 0, 5*time.Second) {
		t.Fatal("the close did not publish")
	}
	publisher.settle(t, 0, nil)
	st.removeInflight(earlierSettled)
	settleEarlier(nil, earlier)
	select {
	case err := <-closing:
		assertAny(nil, err, t)
	case <-time.After(5 * time.Second):
		t.Fatal("CloseWithError did not return")
	}
	assertAny(true, ctx.IsClosed(), t)
	assertAny(int32(0), ctx.GetPendingCount(), t)
}
