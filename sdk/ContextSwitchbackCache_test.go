package sdk

import (
	"encoding/json"
	"runtime"
	"testing"
	"time"

	"github.com/absmartly/go-sdk/sdk/jsonmodels"
)

// A legal ordinary name used to occupy the same string key as period 0 of
// exp_sb. Both installation paths must preserve two independent decisions,
// before and after warming, and preserve caller-held exposure metadata.
func TestSwitchback_CacheNamespaceDoesNotCollideWithOrdinaryNames(t *testing.T) {
	for _, decode := range []bool{false, true} {
		for _, ordinaryFirst := range []bool{false, true} {
			name := "directSetData"
			if decode {
				name = "deserializer"
			}
			if ordinaryFirst {
				name += "/ordinaryFirst"
			} else {
				name += "/switchbackFirst"
			}
			t.Run(name, func(t *testing.T) {
				var sb = sbDefault(2, sbHour)
				var ordinary = sbUnit(sbExperiment(2, sb.Name+"\x1f0", 2, sbHour))
				ordinary.FullOnVariant = 1
				var data = sbData(sb, ordinary)
				if decode {
					raw, err := json.Marshal(data)
					if err != nil {
						t.Fatal(err)
					}
					data, err = (DefaultContextDataDeserializer{}).Deserialize(raw)
					if err != nil {
						t.Fatal(err)
					}
				}
				var h = sbCreate(t, jsonmodels.ContextData{})
				h.ctx.SetData(data)
				h.at(sbAnchor + 5)
				var names = []string{sb.Name, ordinary.Name}
				if ordinaryFirst {
					names[0], names[1] = names[1], names[0]
				}
				var held = map[string]*Assignment{}
				for _, name := range names {
					held[name] = h.ctx.GetAssignment(name)
				}
				for i := 0; i < 3; i++ {
					for _, name := range names {
						want := 1
						if name == sb.Name {
							want = sbExpected2Arms[0]
						}
						expectInt(t, want, h.treatment(name))
					}
				}
				h.expectPending(2)
				for _, assignment := range held {
					h.ctx.QueueExposure(assignment)
					if !assignment.Exposed.Load().(bool) {
						t.Fatal("warming replaced a collision victim's exposed identity")
					}
				}
				h.expectPending(2)
				var st = h.ctx.state()
				if len(st.assignmentCache_) != 1 || len(st.switchbackCache_) != 1 {
					t.Fatalf("cache slots: ordinary %d, switchback %d", len(st.assignmentCache_), len(st.switchbackCache_))
				}
			})
		}
	}
}

// Full-on makes custom assignments rebuild to equivalent decisions. They
// share Exposed for dedup, but each retains its own resolution timestamp.
func TestSwitchback_CallerResolutionTimestampSurvivesEquivalentRebuild(t *testing.T) {
	for _, original := range []bool{true, false} {
		for _, late := range []bool{false, true} {
			for _, expire := range []bool{false, true} {
				name := "replacement"
				if original {
					name = "original"
				}
				if late {
					name += "/late"
				} else {
					name += "/inPeriod"
				}
				if expire {
					name += "/expiredPredecessor"
				}
				t.Run(name, func(t *testing.T) {
					var experiment = sbDefault(2, sbHour)
					experiment.FullOnVariant = 1
					var h = sbCreate(t, sbData(experiment))
					h.at(sbAnchor + 5)
					var first = h.ctx.GetAssignment(experiment.Name)
					if err := h.ctx.SetCustomAssignment(experiment.Name, 0); err != nil {
						t.Fatal(err)
					}
					h.at(sbAnchor + 10)
					var replacement = h.ctx.GetAssignment(experiment.Name)
					if first.Exposed != replacement.Exposed {
						t.Fatal("equivalent rebuild must keep the shared dedup flag")
					}
					if expire {
						for i := 0; i < switchbackRetiredSlots+2; i++ {
							h.at(sbAnchor + 11 + int64(i))
							h.ctx.GetAssignment(experiment.Name)
						}
					}
					var queued, other = replacement, first
					var want = sbAnchor + 10
					if original {
						queued, other = first, replacement
						want = sbAnchor + 5
					}
					if late {
						h.at(sbAnchor + sbHour + 20)
					} else {
						h.at(sbAnchor + 50)
						want = sbAnchor + 50
					}
					h.ctx.QueueExposure(queued)
					h.ctx.QueueExposure(other)
					h.expectPending(1)
					var exposures = queuedExposures(h.ctx)
					if exposures[0].ExposedAt != want {
						t.Fatalf("timestamp %d, want caller's resolution %d", exposures[0].ExposedAt, want)
					}
				})
			}
		}
	}
}

// Caller identity bookkeeping must not keep caller copies, their cache, or
// the context alive. Values deliberately do not reference the Assignment.
func TestSwitchback_CallerResolutionIdentitiesAreReclaimed(t *testing.T) {
	var h = sbCreate(t, sbData(sbDefault(2, sbHour)))
	func() {
		for i := 0; i < 100; i++ {
			h.ctx.GetAssignment("exp_sb")
		}
	}()
	var registry = h.ctx.state().switchbackAssignments_
	var deadline = time.Now().Add(5 * time.Second)
	for {
		runtime.GC()
		registry.mu.Lock()
		var count = len(registry.slots)
		registry.mu.Unlock()
		if count == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("retained %d abandoned caller identities", count)
		}
		runtime.Gosched()
	}
	runtime.KeepAlive(h)
}
