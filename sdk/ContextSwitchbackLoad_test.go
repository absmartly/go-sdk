package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/absmartly/go-sdk/sdk/future"
	"github.com/absmartly/go-sdk/sdk/internal"
	"github.com/absmartly/go-sdk/sdk/jsonmodels"
)

// Switchbacks load through the plain ContextData path, as holdouts do: the
// default client decodes the switchback fields into jsonmodels.Experiment,
// and CreateContext, CreateContextWith and SetData serve the schedule from
// them. GetData returns them as installed.

// sbHTTP is HttpMock with the body readable through resty's Body.
type sbHTTP struct{ HttpMock }

func (h sbHTTP) Get(string, map[string]string, map[string]string) *future.Future {
	return future.Call(func() (future.Value, error) {
		return h.response().SetBody([]byte(h.bodyString)), nil
	})
}

func sbBody(t *testing.T, data jsonmodels.ContextData) string {
	t.Helper()
	var raw, err = json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func sbLoadConfig() ContextConfig {
	var config = CreateDefaultContextConfig()
	config.PublishDelay_ = -1
	config.RefreshInterval_ = -1
	config.Units_[sbUnitType] = sbUID
	config.Attributes_ = map[string]interface{}{sbClusterPath: sbClusterKey}
	return config
}

// sbExpectScheduled checks the context served the switchback's scheduled arm
// for the current period: a unit experiment on the same definition would
// draw by the unit hash instead.
func sbExpectScheduled(t *testing.T, ctx *Context, want int) {
	t.Helper()
	var variant, err = ctx.PeekTreatment("exp_sb")
	if err != nil {
		t.Fatal(err)
	}
	expectInt(t, want, variant)
	var assignment = ctx.GetAssignment("exp_sb")
	if assignment.UnitType != sbUnitType {
		t.Fatalf("served under %q, want the serving unit %q", assignment.UnitType, sbUnitType)
	}
}

// The default client decodes the switchback fields and CreateContext serves
// the schedule; the fields round-trip through GetData.
func TestSwitchbackLoad_CreateContextServesFromTheClient(t *testing.T) {
	var data = sbData(sbDefault(2, sbHour))
	var client = CreateClient(ClientConfig{Deserializer_: DefaultContextDataDeserializer{}, Endpoint_: "https://localhost/v1",
		ApiKey_: "key", Application_: "website", Environment_: "dev"}, sbHTTP{HttpMock{bodyString: sbBody(t, data)}})
	var value, err = client.GetContextData().Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var decoded = value.(jsonmodels.ContextData)
	if e := decoded.Experiments[0]; e.RandomizationType != "switchback" || len(e.SwitchbackClusters) != 1 ||
		e.SwitchbackStartAt == nil || *e.SwitchbackStartAt != sbAnchor || e.SwitchbackPeriodMs == nil || *e.SwitchbackPeriodMs != sbHour {
		t.Fatalf("decoded switchback fields %+v", e)
	}
	var abs = Create(ABSmartlyConfig{Client_: client})
	var ctx = createContext(&sbClock{now: sbAnchor + 5}, sbLoadConfig(), abs.ContextDataProvider_.GetContextData(),
		abs.ContextDataProvider_, abs.ContextEventHandler_, nil, abs.VariableParser_, AudienceMatcher{abs.AudienceDeserializer_}, "", "")
	ctx.WaitUntilReady()
	sbExpectScheduled(t, ctx, sbExpected2Arms[0])
	installed, err := ctx.GetData()
	if err != nil {
		t.Fatal(err)
	}
	assertAny(decoded, installed, t)
}

// SetData installs a switchback from plain ContextData, and a later SetData
// without one turns it back into nothing served.
func TestSwitchbackLoad_SetDataInstallsAndRemoves(t *testing.T) {
	var h = sbCreate(t, sbData())
	h.ctx.SetData(sbData(sbDefault(2, sbHour)))
	expectInt(t, sbExpected2Arms[1], h.at(sbAnchor+sbHour+5).peek("exp_sb"))
	h.ctx.SetData(sbData(sbUnit(sbDefault(2, sbHour))))
	if h.ctx.state().indexedExperiment("exp_sb").switchback != nil {
		t.Fatal("a SetData without the switchback fields kept the switchback")
	}
}

// A context keeps its own copy of the switchback fields: editing the
// caller's slice after SetData changes nothing served.
func TestSwitchbackLoad_SetDataKeepsItsOwnCopy(t *testing.T) {
	var data = sbData(sbDefault(2, sbHour))
	var h = sbCreate(t, sbData())
	h.ctx.SetData(data)
	data.Experiments[0].SwitchbackPeriodMs = nil
	data.Experiments[0].RandomizationType = ""
	expectInt(t, sbExpected2Arms[1], h.at(sbAnchor+sbHour+5).peek("exp_sb"))
}

// An unchanged full-on switchback with an empty split reuses its slot: three
// reads in one period queue one exposure.
func TestSwitchbackLoad_EmptyFullOnSwitchbackDoesNotDuplicateExposure(t *testing.T) {
	var experiment = sbDefault(1, sbHour)
	experiment.FullOnVariant = 1
	experiment.Split = []float64{}
	var h = sbCreate(t, sbData(experiment))
	for i := 0; i < 3; i++ {
		var got, err = h.ctx.GetTreatment("exp_sb")
		if err != nil || got != 1 {
			t.Fatalf("read %d: got %d, want full-on arm 1", i, got)
		}
	}
	if exposures := queuedExposures(h.ctx); len(exposures) != 1 {
		t.Fatalf("queued %d exposures, want 1: %+v", len(exposures), exposures)
	}
}

// An initial data future that has already settled with a value that is not
// context data fails the context with a TypeError, as a pending one does.
func TestSwitchbackLoad_SettledInvalidDataFutureFailsTheContext(t *testing.T) {
	var logger = &hoLogger{}
	var errorsLogged []interface{}
	logger.onEvent = func(event EventType, data interface{}) {
		if event == Error {
			errorsLogged = append(errorsLogged, data)
		}
	}
	var settled, done = future.New()
	done(nil, nil)
	var ctx = CreateContext(internal.FixedClock{Millis_: hoMillis}, sbLoadConfig(), settled, &hoProvider{}, &hoPublisher{}, logger,
		DefaultVariableParser{}, AudienceMatcher{DefaultAudienceDeserializer{}})
	if !ctx.IsReady() || !ctx.IsFailed() {
		t.Fatalf("ready %v, failed %v; want a failed context", ctx.IsReady(), ctx.IsFailed())
	}
	if len(errorsLogged) != 1 {
		t.Fatalf("logged %d errors, want 1: %v", len(errorsLogged), errorsLogged)
	}
	var err, ok = errorsLogged[0].(*TypeError)
	if !ok || err.Error() != "type assertion failed: expected jsonmodels.ContextData, got <nil>" {
		t.Fatalf("logged %#v", errorsLogged[0])
	}
}

// A literal whose switchback's Index_ entry is edited keeps serving the
// schedule: periods 0 to 3 draw the same arms before and after an audience
// edit. An edit to its switchback identity (the period) starts a new
// generation, so the cached slot is not reused.
func TestSwitchbackLoad_LiteralIndexEditKeepsServingTheSchedule(t *testing.T) {
	var sb = sbDefault(2, sbHour)
	var literal = audienceLiteral(sb)
	var clock = &sbClock{now: sbAnchor + 5}
	literal.Clock_ = clock
	literal.Units_ = map[string]string{sbUnitType: sbUID}
	literal.Attributes_ = []interface{}{}
	literal.SetData(sbData(sb))
	if err := literal.SetAttribute(sbClusterPath, sbClusterKey); err != nil {
		t.Fatal(err)
	}
	var schedule = func() []int {
		var arms = make([]int, 4)
		for period := range arms {
			clock.set(sbAnchor + int64(period)*sbHour + 5)
			arms[period] = treatmentPeek(t, literal, "exp_sb")
		}
		return arms
	}
	expectValue(t, sbExpected2Arms[:4], schedule())
	var generation = literal.state().indexedExperiment("exp_sb").switchback.generation

	var edited = literal.Index_["exp_sb"]
	edited.Data.Audience = `{"filter":[{"value":true}]}`
	literal.Index_["exp_sb"] = edited
	expectValue(t, sbExpected2Arms[:4], schedule())
	var indexed = literal.state().indexedExperiment("exp_sb")
	if indexed.switchback == nil || indexed.switchback.generation != generation {
		t.Fatalf("an audience edit changed the switchback: %+v, generation %d", indexed.switchback, generation)
	}

	var period = int64(2 * sbHour)
	edited = literal.Index_["exp_sb"]
	edited.Data.SwitchbackPeriodMs = &period
	literal.Index_["exp_sb"] = edited
	clock.set(sbAnchor + 5)
	treatmentPeek(t, literal, "exp_sb")
	if indexed = literal.state().indexedExperiment("exp_sb"); indexed.switchback.generation == generation {
		t.Fatal("a period edit kept the switchback generation")
	}
}

// An unchanged entry synchronizes while another reader holds ContextLock_:
// only a rebuild needs that lock exclusively.
func TestSwitchbackLoad_UnchangedLiteralSyncTakesNoExclusiveContextLock(t *testing.T) {
	var literal = audienceLiteral(sbUnit(sbDefault(2, sbHour)))
	var state = literal.state()
	literal.syncLiteralExperiment(state, "exp_sb")
	literal.ContextLock_.RLock()
	var done = make(chan struct{})
	go func() {
		literal.syncLiteralExperiment(state, "exp_sb")
		close(done)
	}()
	select {
	case <-done:
		literal.ContextLock_.RUnlock()
	case <-time.After(time.Second):
		literal.ContextLock_.RUnlock()
		<-done
		t.Fatal("unchanged literal synchronization waited for an exclusive context lock")
	}
}

func TestSwitchbackLoad_LiteralIdentityEdits(t *testing.T) {
	for name, edit := range map[string]func(*jsonmodels.Experiment){
		"start":      func(e *jsonmodels.Experiment) { e.SwitchbackStartAt = sbInt64(sbAnchor - sbHour) },
		"clusters":   func(e *jsonmodels.Experiment) { e.SwitchbackClusters = sbClusters(sbUnitType, "other") },
		"allow list": func(e *jsonmodels.Experiment) { e.SwitchbackClusterValues = []string{"other"} },
		"design":     func(e *jsonmodels.Experiment) { e.SwitchbackDesignType = "other" },
		"unit":       func(e *jsonmodels.Experiment) { e.RandomizationType = "unit" },
	} {
		t.Run(name, func(t *testing.T) {
			var sb = sbDefault(2, sbHour)
			var literal = audienceLiteral(sb)
			literal.Clock_ = &sbClock{now: sbAnchor + sbHour + 5}
			literal.Units_ = map[string]string{sbUnitType: sbUID}
			literal.SetData(sbData(sb))
			_ = literal.SetAttribute(sbClusterPath, sbClusterKey)
			treatmentPeek(t, literal, "exp_sb")
			var generation = literal.state().indexedExperiment("exp_sb").switchback.generation
			var edited = literal.Index_["exp_sb"]
			edit(&edited.Data)
			literal.Index_["exp_sb"] = edited
			treatmentPeek(t, literal, "exp_sb")
			var next = literal.state().indexedExperiment("exp_sb").switchback
			if name == "unit" {
				if next != nil {
					t.Fatal("unit edit kept the switchback")
				}
			} else if next == nil || next.generation == generation {
				t.Fatal("switchback identity edit kept its generation")
			}
		})
	}
}

// A unit-only literal edited into a switchback enables the rebuild gates,
// so a later audience edit before exposure is observed.
func TestSwitchbackLoad_LiteralTransitionEnablesRebuildGates(t *testing.T) {
	var sb = sbDefault(2, sbHour)
	sb.RandomizationType = "unit"
	var literal = audienceLiteral(sb)
	literal.Clock_ = &sbClock{now: sbAnchor + sbHour + 5}
	literal.Units_ = map[string]string{sbUnitType: sbUID}
	literal.SetData(sbData(sb))
	_ = literal.SetAttribute(sbClusterPath, sbClusterKey)
	var edited = literal.Index_["exp_sb"]
	edited.Data.RandomizationType = "switchback"
	literal.Index_["exp_sb"] = edited
	expectInt(t, 1, treatmentPeek(t, literal, "exp_sb"))
	edited = literal.Index_["exp_sb"]
	edited.Data.AudienceStrict = true
	edited.Data.Audience = `{"filter":[{"value":false}]}`
	literal.Index_["exp_sb"] = edited
	expectInt(t, 0, treatmentPeek(t, literal, "exp_sb"))
}

// Unused schedule metadata on an ordinary experiment does not require
// switchback identity work; a transition into a switchback still does.
func TestSwitchbackLoad_OrdinaryLiteralIgnoresUnusedSchedule(t *testing.T) {
	var a = jsonmodels.Experiment{Name: "unit"}
	var b = a
	b.SwitchbackStartAt = sbInt64(sbAnchor)
	b.SwitchbackPeriodMs = sbInt64(sbHour)
	b.SwitchbackClusters = sbClusters(sbUnitType, sbClusterPath)
	if !sameLiteralSwitchback(&a, &b) {
		t.Fatal("ordinary definition compared unused schedule fields")
	}
	b.RandomizationType = "switchback"
	if sameLiteralSwitchback(&a, &b) {
		t.Fatal("ordinary-to-switchback transition was ignored")
	}
}

type sbReentrantClock struct {
	ctx      *Context
	now      int64
	callback func()
}

func (c *sbReentrantClock) Millis() int64 {
	if c.callback != nil {
		var callback = c.callback
		c.callback = nil
		callback()
	}
	_ = c.ctx.SetOverride("other", 1)
	return c.now
}

// Both cached lookup and a cold build read customer clocks without holding
// ContextLock_. A refresh from that callback must be seen by the read.
func TestSwitchbackLoad_ReentrantClockDoesNotHoldContextLock(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cached=%v", cached), func(t *testing.T) {
			var h = sbCreate(t, sbData(sbDefault(2, sbHour)))
			if cached {
				h.peek("exp_sb")
			}
			var clock = &sbReentrantClock{ctx: h.ctx, now: sbAnchor + sbHour + 5}
			clock.callback = func() {
				var fresh = sbDefault(2, sbHour)
				fresh.Iteration = 2
				h.ctx.SetData(sbData(fresh))
			}
			h.ctx.Clock_.(*contextClock).Clock = clock
			var done = make(chan int, 1)
			go func() { v, _ := h.ctx.GetTreatment("exp_sb"); done <- v }()
			select {
			case v := <-done:
				expectInt(t, sbExpected2Arms[1], v)
			case <-time.After(time.Second):
				t.Fatal("clock callback deadlocked against the context lock")
			}
			if a := h.ctx.GetAssignment("exp_sb"); a.Iteration != 2 {
				t.Fatalf("served stale iteration %d", a.Iteration)
			}
		})
	}
}

// A unit lookup can miss its cache just before a refresh installs a
// switchback. The build path must read its clock unlocked too.
func TestSwitchbackLoad_ColdBuildReadsReentrantClockUnlocked(t *testing.T) {
	var h = sbCreate(t, sbData(sbDefault(2, sbHour)))
	var clock = &sbReentrantClock{ctx: h.ctx, now: sbAnchor + sbHour + 5}
	h.ctx.Clock_.(*contextClock).Clock = clock
	var done = make(chan *cachedAssignment, 1)
	go func() {
		var at = clockReading{clock: h.ctx.Clock_}
		done <- h.ctx.buildAssignment(h.ctx.state(), "exp_sb", &at)
	}()
	select {
	case entry := <-done:
		expectInt(t, sbExpected2Arms[1], entry.assignment.Variant)
	case <-time.After(time.Second):
		t.Fatal("cold build read the clock under ContextLock_")
	}
}

// A clock callback that refreshes the definition is seen by the read that
// called the clock: a cached switchback made strict and mismatched serves
// the new definition's control, and a cold build draws on the new grid.
func TestSwitchbackLoad_ReadUsesTheDefinitionInstalledByTheClock(t *testing.T) {
	t.Run("cached", func(t *testing.T) {
		var h = sbCreateAt(t, sbAnchor+sbHour+5, map[string]string{sbUnitType: sbUID}, sbData(sbDefault(2, sbHour)))
		h.peek("exp_sb")
		var fresh = sbDefault(2, sbHour)
		fresh.Audience, fresh.AudienceStrict = `{"filter":[{"value":false}]}`, true
		var clock = &sbReentrantClock{ctx: h.ctx, now: sbAnchor + sbHour + 5}
		clock.callback = func() { h.ctx.SetData(sbData(fresh)) }
		h.ctx.Clock_.(*contextClock).Clock = clock
		var done = make(chan int, 1)
		go func() { v, _ := h.ctx.GetTreatment("exp_sb"); done <- v }()
		select {
		case v := <-done:
			if v != 0 || !h.ctx.GetAssignment("exp_sb").AudienceMismatch {
				t.Fatalf("served the superseded definition: variant %d", v)
			}
		case <-time.After(time.Second):
			t.Fatal("clock callback deadlocked against the context lock")
		}
	})
	t.Run("cold build", func(t *testing.T) {
		var h = sbCreateAt(t, sbAnchor+sbHour+5, map[string]string{sbUnitType: sbUID}, sbData(sbDefault(2, sbHour)))
		var clock = &sbReentrantClock{ctx: h.ctx, now: sbAnchor + sbHour + 5}
		clock.callback = func() { h.ctx.SetData(sbData(sbDefault(2, 2*sbHour))) }
		h.ctx.Clock_.(*contextClock).Clock = clock
		var at = clockReading{clock: h.ctx.Clock_}
		var entry = h.ctx.buildAssignment(h.ctx.state(), "exp_sb", &at)
		if entry.switchback.period != 0 || entry.assignment.Variant != sbExpected2Arms[0] {
			t.Fatalf("built on the superseded grid: period %d variant %d", entry.switchback.period, entry.assignment.Variant)
		}
	})
}

// A literal entry edited while another reader waits for the rebuild locks is
// installed once: the reader that gets the locks second finds the first
// one's index and keeps it.
func TestSwitchbackLoad_LiteralRebuildRechecksAfterTheLocks(t *testing.T) {
	var sb = sbDefault(2, sbHour)
	var literal = audienceLiteral(sb)
	literal.Clock_ = &sbClock{now: sbAnchor + 5}
	literal.Units_ = map[string]string{sbUnitType: sbUID}
	literal.SetData(sbData(sb))
	var state = literal.state()
	var edited = literal.Index_["exp_sb"]
	edited.Data.Audience = `{"filter":[{"value":true}]}`
	literal.Index_["exp_sb"] = edited
	var mismatches = make(chan struct{}, 2)
	var release = make(chan struct{})
	var installs int
	beforeLiteralRebuild = func() { mismatches <- struct{}{}; <-release }
	afterLiteralInstall = func() { installs++ }
	defer func() { beforeLiteralRebuild, afterLiteralInstall = nil, nil }()
	var done = make(chan struct{}, 2)
	for i := 0; i < 2; i++ {
		go func() { literal.syncLiteralExperiment(state, "exp_sb"); done <- struct{}{} }()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-mismatches:
		case <-time.After(time.Second):
			close(release)
			t.Fatal("worker did not reach mismatch barrier")
		}
	}
	close(release)
	for i := 0; i < 2; i++ {
		<-done
	}
	if installs != 1 {
		t.Fatalf("installed %d indexes, want one", installs)
	}

}

// Reads made while the initial data future is pending do not panic, as in
// v1.3.0: before any index is installed both gates are off and the read
// returns the unassigned fallback.
func TestSwitchbackLoad_ReadsWhileTheInitialLoadIsPending(t *testing.T) {
	var pending, _ = future.New()
	var ctx = CreateContext(internal.FixedClock{Millis_: hoMillis}, CreateDefaultContextConfig(), pending, nil, nil, nil,
		DefaultVariableParser{}, AudienceMatcher{DefaultAudienceDeserializer{}})
	var assignment = ctx.GetAssignment("exp_sb")
	if assignment.Assigned || assignment.Variant != 0 {
		t.Fatalf("pending read assigned %+v", *assignment)
	}
	if keyed, heldOut := ctx.state().gates(); keyed || heldOut {
		t.Fatalf("gates on before any install: keyed %v, heldOut %v", keyed, heldOut)
	}
}

// A payload that repeats an experiment name serves the last entry, as the
// index does, wherever a switchback is involved: a full-on unit experiment
// after a switchback of the same name serves its full-on variant and keeps
// no switchback rules, and a switchback after a covered unit experiment takes
// no holdout coverage from it.
func TestSwitchbackLoad_RepeatedNameKeepsTheLastEntrysServing(t *testing.T) {
	t.Run("switchback then unit", func(t *testing.T) {
		var sb = sbDefault(2, sbHour)
		sb.AssignmentRules = `{"rules":[{"or":[{"value":true}],"variant":0,"environments":[]}]}`
		var unit = sbUnit(sbDefault(2, sbHour))
		unit.FullOnVariant = 1
		var h = sbCreate(t, sbData(sb, unit))
		var indexed = h.ctx.state().indexedExperiment("exp_sb")
		if indexed.switchback != nil || indexed.rules != nil {
			t.Fatalf("the later unit entry kept the switchback's serving: switchback %v, rules %v", indexed.switchback, indexed.rules)
		}
		expectInt(t, 1, h.at(sbAnchor+5).peek("exp_sb"))
	})
	t.Run("covered unit then switchback", func(t *testing.T) {
		var unit = sbUnit(sbDefault(2, sbHour))
		unit.HoldoutIds = []int{11}
		var data = sbData(unit, sbDefault(2, sbHour))
		data.Holdouts = []jsonmodels.Holdout{hoHoldoutA()}
		var h = sbCreate(t, data)
		var indexed = h.ctx.state().indexedExperiment("exp_sb")
		if indexed.switchback == nil || indexed.holdouts != nil {
			t.Fatalf("the later switchback kept the earlier coverage: %+v", indexed.holdouts)
		}
	})
}

// A payload without switchbacks that repeats a name keeps v1.3.0's
// behaviour exactly: an earlier entry's assignment rules and holdout coverage
// survive a later entry without them.
func TestSwitchbackLoad_RepeatedNameWithoutSwitchbacksKeepsV130(t *testing.T) {
	t.Run("rules", func(t *testing.T) {
		var first = ruleExperiment("dup", rulesJSON(`{"type":"assign","variant":2}`))
		var second = ruleExperiment("dup", "")
		var ctx, _ = newRuleContext(t, "production", withUnit(), first, second)
		var variant, err = ctx.PeekTreatment("dup")
		if err != nil {
			t.Fatal(err)
		}
		expectInt(t, 2, variant)
	})
	t.Run("coverage", func(t *testing.T) {
		var covered = hoExperiment(1, "dup", hoUnitType, 0, 11)
		var plain = hoExperiment(1, "dup", hoUnitType, 0)
		var h = hoCreateFor(t, hoUID, hoData([]jsonmodels.Holdout{hoHoldoutA()}, covered, plain))
		expectInt(t, 0, h.peek("dup"))
		h.treatment("dup")
		h.expectPublished(hoExposure(hoUnitType, 11, "holdout_a", 0))
	})
}

// A variable read that resolved a switchback before its linked unit was set
// sees SetUnit's eviction while it checks the non-participant's holdout arms,
// resolves again with the unit, and serves and exposes the scheduled arm.
func TestSwitchbackLoad_InFlightVariableReadSeesSetUnit(t *testing.T) {
	var h = sbCreateAt(t, sbAnchor+5, map[string]string{}, sbData(sbDefault(2, sbHour)))
	var armed = true
	beforeHoldoutArms = func() {
		if armed {
			armed = false
			if err := h.ctx.SetUnit(sbUnitType, sbUID); err != nil {
				t.Fatal(err)
			}
		}
	}
	defer func() { beforeHoldoutArms = nil }()
	expectValue(t, sbExpected2Arms[0], h.variable("sb.arm"))
	if armed {
		t.Fatal("the hook did not run")
	}
	var queued = queuedExposures(h.ctx)
	if len(queued) != 1 || queued[0].Name != "exp_sb" || queued[0].Variant != sbExpected2Arms[0] || !queued[0].Assigned {
		t.Fatalf("queued %+v, want the scheduled arm's exposure", queued)
	}
}

// Equivalent same-period rebuilds share the exposed flag and retirement
// with their predecessor. Expiring the oldest of them from the retired window
// must not claim and retire those shared flags while the current slot still
// holds them: an Assignment the caller got before the expiry is still the
// current decision and exposes once.
func TestSwitchbackLoad_ExpiryKeepsASharedClaimTheCurrentSlotHolds(t *testing.T) {
	var experiment = sbDefault(2, sbHour)
	experiment.FullOnVariant = 1
	var h = sbCreate(t, sbData(experiment))
	h.at(sbAnchor + 5)
	var held = h.ctx.GetAssignment("exp_sb")
	for i := 0; i < switchbackRetiredSlots+3; i++ {
		_ = h.ctx.SetCustomAssignment("exp_sb", i%2)
		h.ctx.GetAssignment("exp_sb")
	}
	if held.Exposed != h.ctx.getAssignment("exp_sb").assignment.Exposed {
		t.Fatal("fixture: the rebuilds no longer share the exposed flag")
	}
	h.ctx.QueueExposure(held)
	h.expectPending(1)
}

// The other holders of a shared flag count too: a period slot that kept the
// flag while later periods' rebuilds push its predecessor out of the window,
// and the slot of a read before the start (cached under the experiment's own
// name) that kept it while rebuilds in period 0 do.
func TestSwitchbackLoad_ExpiryKeepsASharedClaimAnotherSlotHolds(t *testing.T) {
	for name, tc := range map[string]struct{ held, rebuilt int64 }{
		"another period":   {sbAnchor + 5, sbAnchor + sbHour + 5},
		"before the start": {sbAnchor - 5, sbAnchor + 5},
	} {
		t.Run(name, func(t *testing.T) {
			var experiment = sbDefault(2, sbHour)
			experiment.FullOnVariant = 1
			var h = sbCreateAt(t, tc.held, map[string]string{sbUnitType: sbUID}, sbData(experiment))
			var held = h.ctx.GetAssignment("exp_sb")
			_ = h.ctx.SetCustomAssignment("exp_sb", 0)
			h.ctx.GetAssignment("exp_sb")
			if held.Exposed != h.ctx.getAssignment("exp_sb").assignment.Exposed {
				t.Fatal("fixture: the rebuild no longer shares the exposed flag")
			}
			h.at(tc.rebuilt)
			for i := 0; i < switchbackRetiredSlots+2; i++ {
				_ = h.ctx.SetCustomAssignment("exp_sb", (i+1)%2)
				h.ctx.GetAssignment("exp_sb")
			}
			h.ctx.QueueExposure(held)
			h.expectPending(1)
		})
	}
}

// sbResolutionKey publishes a different cluster for each cluster
// resolution. Each resolution validates and reads the same single encoding.
type sbResolutionKey struct{ calls *int }

func (k sbResolutionKey) MarshalJSON() ([]byte, error) {
	*k.calls++
	if *k.calls == 1 {
		return []byte(`"porto"`), nil
	}
	return []byte(`"lisbon"`), nil
}

// A cold audience makes the first build return a parse request before the
// slot is cached; the retry reuses the cluster it already read, so the slot
// is keyed by the first resolution, as the README promises (the cluster is
// read once, at the period's first read).
func TestSwitchbackLoad_ColdAudienceRetryKeepsTheFirstClusterRead(t *testing.T) {
	var sb = sbDefault(2, sbHour)
	sb.Audience = `{"filter":[{"value":true}]}`
	var calls int
	var h = sbCreate(t, sbData(sb))
	h.setAttribute(sbClusterPath, sbResolutionKey{&calls})
	h.at(sbAnchor + 5).peek("exp_sb")
	var slot = h.ctx.getAssignment("exp_sb").switchback
	if slot.serving.clusterKey != "porto" || calls != 1 {
		t.Fatalf("the slot is keyed %q after %d marshal calls, want the first resolution %q from 1", slot.serving.clusterKey, calls, "porto")
	}
}

// sbOpaqueStore is a struct cluster attribute: encoding/json, not the SDK's
// own walk, encodes it, so its nesting is checked from that encoding.
type sbOpaqueStore struct {
	Key  string
	Deep interface{}
}

func sbNestedMaps(n int) interface{} {
	var value interface{} = "leaf"
	for i := 0; i < n; i++ {
		value = map[string]interface{}{"next": value}
	}
	return value
}

// The 64-container nesting limit holds for a value encoding/json encodes
// itself (a struct), as it does for maps and slices: a key beside a branch
// nested 65 containers deep gives no cluster, and one 63 deep (64 with the
// struct) still does.
func TestSwitchbackLoad_OpaqueValueObeysTheDepthLimit(t *testing.T) {
	var path = parseSwitchbackPath("store/Key")
	if got := path.resolveAttribute(sbOpaqueStore{Key: "store-42", Deep: sbNestedMaps(63)}); got != "store-42" {
		t.Fatalf("a struct within the limit gave %q", got)
	}
	if got := path.resolveAttribute(sbOpaqueStore{Key: "store-42", Deep: sbNestedMaps(64)}); got != "" {
		t.Fatalf("a struct over the limit gave %q, want no cluster", got)
	}
}

// A typed nil map or slice encodes as null, as an untyped nil does, so it
// spends no container depth: at the limit it does not suppress a sibling key.
func TestSwitchbackLoad_TypedNilContainerSpendsNoDepth(t *testing.T) {
	var path = parseSwitchbackPath("store/key")
	for name, leaf := range map[string]interface{}{"untyped nil": nil, "nil map": map[string]interface{}(nil), "nil slice": []interface{}(nil)} {
		var deep interface{} = leaf
		for i := 0; i < switchbackMaxDepth-1; i++ {
			deep = map[string]interface{}{"next": deep}
		}
		// The attribute value is the root container (depth 1); deep adds
		// switchbackMaxDepth-1 more, so a nil leaf would be the 65th.
		var value = map[string]interface{}{"key": "store-42", "deep": deep}
		if got := path.resolveAttribute(value); got != "store-42" {
			t.Errorf("%s at the limit gave %q, want the sibling key", name, got)
		}
	}
}

// sbHookDeserializer runs its hook once, during the first audience parse.
type sbHookDeserializer struct{ hook *func() }

func (d sbHookDeserializer) Deserialize(bytes []byte, offset int, length int) (map[string]interface{}, error) {
	if hook := *d.hook; hook != nil {
		*d.hook = nil
		hook()
	}
	return DefaultAudienceDeserializer{}.Deserialize(bytes, offset, length)
}

// The retry reuses the first cluster read only for the definition it was read
// under: a refresh during the cold parse that re-points the cluster path
// keys the slot from the new path.
func TestSwitchbackLoad_ColdAudienceRetryReadsTheClusterOfANewDefinition(t *testing.T) {
	var sb = sbDefault(2, sbHour)
	sb.Audience = `{"filter":[{"value":true}]}`
	var h = sbCreate(t, sbData(sb))
	h.setAttribute("other_key", "store-other")
	var hook func()
	h.ctx.AudienceMatcher_ = AudienceMatcher{sbHookDeserializer{&hook}}
	var moved = sb
	moved.SwitchbackClusters = sbClusters(sbUnitType, "other_key")
	hook = func() { h.refresh(moved) }
	h.at(sbAnchor + 5).peek("exp_sb")
	if hook != nil {
		t.Fatal("fixture: the audience was not parsed")
	}
	if key := h.ctx.getAssignment("exp_sb").switchback.serving.clusterKey; key != "store-other" {
		t.Fatalf("the slot is keyed %q, want the new definition's %q", key, "store-other")
	}
}

// Brackets inside an opaque value's strings, escaped quotes included, are
// text and spend no depth.
func TestSwitchbackLoad_OpaqueDepthSkipsStrings(t *testing.T) {
	var path = parseSwitchbackPath("store/Key")
	var note = strings.Repeat("[{", 80) + `\"` + strings.Repeat("[", 80)
	if got := path.resolveAttribute(sbOpaqueNote{Key: "store-42", Note: note}); got != "store-42" {
		t.Fatalf("brackets inside a string gave %q", got)
	}
}

type sbOpaqueNote struct {
	Key  string
	Note string
}

// A switchback transition invalidates the ordinary slot even with unchanged
// experiment identity and no usable period.
func TestSwitchbackLoad_OrdinaryToUnservableSwitchbackSameIdentity(t *testing.T) {
	sb := sbDefault(2, sbHour)
	sb.SwitchbackStartAt = nil
	ordinary := sb
	ordinary.RandomizationType = ""
	h := sbCreate(t, sbData(ordinary))
	before := h.ctx.getAssignment("exp_sb")
	if before.switchback != nil {
		t.Fatal("fixture did not start ordinary")
	}
	h.refresh(sb)
	after := h.ctx.getAssignment("exp_sb")
	if after.switchback == nil || !after.switchback.silent {
		t.Fatalf("served cached ordinary decision after switchback transition: slot=%+v variant=%d", after.switchback, after.assignment.Variant)
	}
	h.ctx.QueueExposure(after.assignment)
	h.expectPending(0)
}

// A warmed switchback GetTreatment is served from the cache under the read
// lock: it completes while another reader holds ContextLock_.
func TestSwitchbackLoad_WarmedTreatmentTakesOnlyTheReadLock(t *testing.T) {
	var h = sbCreate(t, sbData(sbDefault(2, sbHour)))
	h.at(sbAnchor + 5)
	h.treatment("exp_sb")
	h.ctx.ContextLock_.RLock()
	var done = make(chan int, 1)
	go func() { v, _ := h.ctx.GetTreatment("exp_sb"); done <- v }()
	select {
	case <-done:
		h.ctx.ContextLock_.RUnlock()
	case <-time.After(time.Second):
		h.ctx.ContextLock_.RUnlock()
		<-done
		t.Fatal("a warmed switchback read waited for the exclusive context lock")
	}
}

// A switchback GetTreatment through a value copy reads its root: an override
// set on the root after the slot was cached is served through a copy whose
// Overrides_ was replaced, also after the root's Clock_ was replaced (the
// copy then reaches the root through manualRoot).
func TestSwitchbackLoad_CopyTreatmentReadsTheRootsOverride(t *testing.T) {
	for _, replaceClock := range []bool{false, true} {
		t.Run(fmt.Sprintf("replaced clock=%v", replaceClock), func(t *testing.T) {
			var h = sbCreate(t, sbData(sbDefault(2, sbHour)))
			h.at(sbAnchor + 5)
			var before = h.treatment("exp_sb")
			if replaceClock {
				h.ctx.Clock_ = h.clock
			}
			var copied = *h.ctx
			copied.Overrides_ = map[interface{}]interface{}{}
			var want = 1 - before
			_ = h.ctx.SetOverride("exp_sb", want)
			var got, _ = copied.GetTreatment("exp_sb")
			expectInt(t, want, got)
		})
	}
}

// GetTreatment looks an experiment up once: a switchback goes straight to its
// own lookup, and an unexposed ordinary decision the fast path found is
// settled without being looked up again. A warmed ordinary PeekTreatment is
// served by the fast path alone.
func TestSwitchbackLoad_TreatmentLooksUpOnce(t *testing.T) {
	var lookups int
	onGetAssignmentAt = func() { lookups++ }
	defer func() { onGetAssignmentAt = nil }()
	var unit = sbUnit(sbDefault(2, sbHour))
	unit.Id, unit.Name = 2, "exp_unit"
	var h = sbCreate(t, sbData(sbDefault(2, sbHour), unit))
	h.at(sbAnchor + 5)
	h.treatment("exp_sb")
	lookups = 0
	h.treatment("exp_sb")
	expectInt(t, 0, lookups)
	h.peek("exp_unit")
	lookups = 0
	h.peek("exp_unit")
	expectInt(t, 0, lookups)
	h.treatment("exp_unit")
	expectInt(t, 0, lookups)
	h.expectPending(2)
}

// A copy made before the root's Clock_ is replaced uses that live clock on
// every public read, including treatment misses, peeks and exposed reads.
func TestSwitchbackLoad_CopyUsesTheRootsReplacementClock(t *testing.T) {
	for _, read := range []string{"treatment", "peek", "assignment", "variable", "peek variable"} {
		t.Run(read, func(t *testing.T) {
			var h = sbCreate(t, sbData(sbDefault(2, sbHour)))
			var copied = *h.ctx
			h.ctx.Clock_ = &sbClock{now: sbAnchor + sbHour + 5}
			var got interface{}
			switch read {
			case "treatment":
				got, _ = copied.GetTreatment("exp_sb")
			case "peek":
				got, _ = copied.PeekTreatment("exp_sb")
			case "assignment":
				got = copied.GetAssignment("exp_sb").Variant
			case "variable":
				v, _ := copied.GetVariableValue("sb.arm", -1)
				got = sbNumber(v)
			case "peek variable":
				v, _ := copied.PeekVariableValue("sb.arm", -1)
				got = sbNumber(v)
			}
			expectValue(t, sbExpected2Arms[1], got)
		})
	}
}

// The first literal read installs a private switchback definition even when
// its public Index_ was already filled before any state existed.
func TestSwitchbackLoad_FreshLiteralInstallsSwitchback(t *testing.T) {
	var lit = audienceLiteral(sbDefault(2, sbHour))
	lit.Units_ = map[string]string{sbUnitType: sbUID}
	lit.Clock_ = &sbClock{now: sbAnchor + sbHour + 5}
	_ = lit.SetAttribute(sbClusterPath, sbClusterKey)
	var got, err = lit.PeekTreatment("exp_sb")
	if err != nil {
		t.Fatal(err)
	}
	expectInt(t, sbExpected2Arms[1], got)
	if lit.state().indexedExperiment("exp_sb").switchback == nil {
		t.Fatal("no private switchback definition")
	}
}

// Installed mutable identity fields must not alias the public literal: an
// in-place edit changes the generation and invalidates its cached slot.
func TestSwitchbackLoad_LiteralInPlaceIdentityEdits(t *testing.T) {
	for name, edit := range map[string]func(*jsonmodels.Experiment){
		"path":       func(e *jsonmodels.Experiment) { e.SwitchbackClusters[0].Path = "region" },
		"allow list": func(e *jsonmodels.Experiment) { e.SwitchbackClusterValues[0] = "other" },
		"start":      func(e *jsonmodels.Experiment) { *e.SwitchbackStartAt -= sbHour },
		"period":     func(e *jsonmodels.Experiment) { *e.SwitchbackPeriodMs *= 2 },
	} {
		for _, setData := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s setData=%v", name, setData), func(t *testing.T) {
				var sb = sbDefault(2, sbHour)
				sb.SwitchbackClusterValues = []string{sbClusterKey, "other"}
				var lit = audienceLiteral(sb)
				lit.Units_ = map[string]string{sbUnitType: sbUID}
				lit.Clock_ = &sbClock{now: sbAnchor + 5}
				if setData {
					lit.SetData(sbData(sb))
				}
				_ = lit.SetAttribute(sbClusterPath, sbClusterKey)
				_ = lit.SetAttribute("region", "other")
				lit.PeekTreatment("exp_sb")
				var before = lit.getAssignment("exp_sb").switchback
				var public = lit.Index_["exp_sb"]
				edit(&public.Data)
				lit.PeekTreatment("exp_sb")
				var after = lit.getAssignment("exp_sb").switchback
				if after == nil || before.generation == after.generation {
					t.Fatal("in-place edit retained old generation")
				}
				if name == "path" && after.serving.clusterKey != "other" {
					t.Fatalf("stale cluster %q", after.serving.clusterKey)
				}
				if name == "allow list" && !after.silent {
					t.Fatal("edited allow-list still eligible")
				}
			})
		}
	}
}

func TestSwitchbackLoad_RepeatedNameOrdersWinningVariableDefinition(t *testing.T) {
	for _, switchback := range []bool{false, true} {
		t.Run(fmt.Sprint(switchback), func(t *testing.T) {
			var first = sbExperiment(1, "dup", 2, sbHour)
			if !switchback {
				first = sbUnit(first)
			}
			var other = sbUnit(sbExperiment(2, "other", 2, sbHour))
			var last = sbUnit(sbExperiment(3, "dup", 2, sbHour))
			other.FullOnVariant, last.FullOnVariant = 1, 1
			for _, e := range []*jsonmodels.Experiment{&first, &other, &last} {
				for i := range e.Variants {
					e.Variants[i].Config = fmt.Sprintf(`{"v":%q}`, e.Name)
				}
			}
			var h = sbCreate(t, sbData(first, other, last))
			var got, err = h.ctx.PeekVariableValue("v", "default")
			if err != nil {
				t.Fatal(err)
			}
			var want = "dup"
			if switchback {
				want = "other"
			}
			expectValue(t, want, got)
		})
	}
}

// A treatment read already holding a silent no-unit slot retries when SetUnit
// retires it before the read settles.
func TestSwitchbackLoad_InFlightTreatmentSeesSetUnit(t *testing.T) {
	var h = sbCreateAt(t, sbAnchor+5, map[string]string{}, sbData(sbDefault(2, sbHour)))
	var armed = true
	afterReadResolve = func() {
		if armed {
			armed = false
			if err := h.ctx.SetUnit(sbUnitType, sbUID); err != nil {
				t.Fatal(err)
			}
		}
	}
	defer func() { afterReadResolve = nil }()
	expectInt(t, sbExpected2Arms[0], h.treatment("exp_sb"))
	var queued = queuedExposures(h.ctx)
	if len(queued) != 1 || queued[0].Name != "exp_sb" || !queued[0].Assigned || queued[0].Variant != sbExpected2Arms[0] {
		t.Fatalf("queued %+v, want scheduled serving exposure", queued)
	}
}

// Split identity uses an owned snapshot, so an in-place grid edit creates a
// new generation and re-resolves the cached cluster.
func TestSwitchbackLoad_LiteralInPlaceSplitEditChangesGeneration(t *testing.T) {
	var sb = sbDefault(2, sbHour)
	var lit = audienceLiteral(sb)
	lit.Units_ = map[string]string{sbUnitType: sbUID}
	lit.Clock_ = &sbClock{now: sbAnchor + 5}
	_ = lit.SetAttribute(sbClusterPath, sbClusterKey)
	lit.PeekTreatment("exp_sb")
	var before = lit.state().indexedExperiment("exp_sb").switchback.generation
	lit.Index_["exp_sb"].Data.Split[0], lit.Index_["exp_sb"].Data.Split[1] = 0.25, 0.75
	lit.PeekTreatment("exp_sb")
	if after := lit.state().indexedExperiment("exp_sb").switchback.generation; after == before {
		t.Fatal("split edit kept generation")
	}
}

// A key supplied only by a losing switchback entry is not left behind empty.
func TestSwitchbackLoad_RepeatedNameDropsKeysWithoutCandidates(t *testing.T) {
	var old = sbExperiment(1, "dup", 2, sbHour)
	for i := range old.Variants {
		old.Variants[i].Config = `{"old_key":1}`
	}
	var winner = sbUnit(sbExperiment(2, "dup", 2, sbHour))
	for i := range winner.Variants {
		winner.Variants[i].Config = `{"new_key":2}`
	}
	var h = sbCreate(t, sbData(old, winner))
	var keys, err = h.ctx.GetVariableKeysAll()
	if err != nil {
		t.Fatal(err)
	}
	if _, found := keys["old_key"]; found {
		t.Fatalf("stale key in %+v", keys)
	}
	if got := keys["new_key"]; len(got) != 1 || got[0] != "dup" {
		t.Fatalf("new_key %+v", got)
	}
}

// An unservable schedule suppresses only the scheduled draw, not full-on.
func TestSwitchbackLoad_UnservableScheduleKeepsEarlierFullOnDecision(t *testing.T) {
	var sb = sbDefault(2, sbHour)
	sb.SwitchbackStartAt, sb.FullOnVariant = nil, 1
	var h = sbCreate(t, sbData(sb))
	expectInt(t, 1, h.treatment("exp_sb"))
	h.expectPending(1)
}

// A read can claim between the absent slot's retirement and seal. It must
// observe retirement first and retry with the newly linked unit.
func TestSwitchbackLoad_ClaimBetweenAbsentRetireAndSealRetries(t *testing.T) {
	var h = sbCreateAt(t, sbAnchor+5, map[string]string{}, sbData(sbDefault(2, sbHour)))
	var held = h.ctx.getAssignment("exp_sb")
	var armed = true
	var at = clockReading{clock: h.ctx.Clock_}
	var status = make(chan exposureStatus, 1)
	beforeAbsentSwitchbackSeal = func(entry *cachedAssignment) {
		if armed && entry == held {
			armed = false
			// The read claims and is admitted while SetUnit is paused
			// between its retirement store and its seal. Bounded: if a lock
			// returned around either side, this fails rather than hangs.
			go func() { status <- h.ctx.queueExposureAt(held.assignment, held, &at) }()
			select {
			case got := <-status:
				status <- got
			case <-time.After(time.Second):
				t.Error("admission blocked on SetUnit's retirement")
			}
		}
	}
	defer func() { beforeAbsentSwitchbackSeal = nil }()
	if err := h.ctx.SetUnit(sbUnitType, sbUID); err != nil {
		t.Fatal(err)
	}
	if armed {
		t.Fatal("seal hook did not run")
	}
	select {
	case got := <-status:
		if got != exposureRetired {
			t.Fatalf("claim status %v, want retired", got)
		}
	default:
		t.Fatal("admission did not complete")
	}
	expectInt(t, sbExpected2Arms[0], h.treatment("exp_sb"))
	h.expectPending(1)
}

func TestSwitchbackLoad_ClaimBeforeAbsentRetirementRetries(t *testing.T) {
	var h = sbCreateAt(t, sbAnchor+5, map[string]string{}, sbData(sbDefault(2, sbHour)))
	var armed = true
	beforeSilentAdmission = func() {
		if armed {
			armed = false
			if err := h.ctx.SetUnit(sbUnitType, sbUID); err != nil {
				t.Fatal(err)
			}
		}
	}
	defer func() { beforeSilentAdmission = nil }()
	expectInt(t, sbExpected2Arms[0], h.treatment("exp_sb"))
	if armed {
		t.Fatal("admission hook did not run")
	}
	h.expectPending(1)
}

// A silent admission that completes before SetUnit retires its slot is a
// valid decision made while the source was absent: it publishes nothing, and
// SetUnit still drops the slot, so the next read resolves with the unit and
// exposes the scheduled arm once.
func TestSwitchbackLoad_SilentAdmissionBeforeRetirementIsValid(t *testing.T) {
	var h = sbCreateAt(t, sbAnchor+5, map[string]string{}, sbData(sbDefault(2, sbHour)))
	var held = h.ctx.getAssignment("exp_sb")
	var at = clockReading{clock: h.ctx.Clock_}
	if got := h.ctx.queueExposureAt(held.assignment, held, &at); got != exposureQueued {
		t.Fatalf("status %v, want queued", got)
	}
	h.expectPending(0)
	if err := h.ctx.SetUnit(sbUnitType, sbUID); err != nil {
		t.Fatal(err)
	}
	if !held.retirement.Load() {
		t.Fatal("SetUnit kept the superseded silent slot")
	}
	if _, kept := h.ctx.AssignmentCache["exp_sb"]; kept {
		t.Fatal("SetUnit kept the superseded silent slot in AssignmentCache")
	}
	expectInt(t, sbExpected2Arms[0], h.treatment("exp_sb"))
	h.expectPending(1)
}

// SetUnit marks an unclaimed silent slot exposed, so a caller still holding
// the pre-unit Assignment cannot queue it.
func TestSwitchbackLoad_SetUnitSealsAHeldSilentAssignment(t *testing.T) {
	var h = sbCreateAt(t, sbAnchor+5, map[string]string{}, sbData(sbDefault(2, sbHour)))
	h.peek("exp_sb")
	var held = h.ctx.GetAssignment("exp_sb")
	if held.Exposed.Load().(bool) {
		t.Fatal("fixture: a peek claimed the silent slot")
	}
	if err := h.ctx.SetUnit(sbUnitType, sbUID); err != nil {
		t.Fatal(err)
	}
	if !held.Exposed.Load().(bool) {
		t.Fatal("SetUnit left the superseded silent Assignment unsealed")
	}
	h.ctx.QueueExposure(held)
	h.expectPending(0)
}
