package sdk

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"

	"github.com/absmartly/go-sdk/sdk/jsonmodels"
)

const (
	publishTargetBytes      = 9 << 20
	publishMaxBytes         = 10 << 20
	publishMaxMessages      = 9000
	publishMaxRejections    = 2
	publishRecoveryAttempts = 32
)

func batchClient(handler ContextEventHandler) (Client, bool) {
	var source ClientI
	switch h := handler.(type) {
	case DefaultContextEventHandler:
		source = h.client_
	case *DefaultContextEventHandler:
		source = h.client_
	default:
		return Client{}, false
	}
	var client Client
	switch c := source.(type) {
	case Client:
		client = c
	case *Client:
		client = *c
	default:
		return Client{}, false
	}
	switch client.serializer_.(type) {
	case DefaultContextEventSerializer, *DefaultContextEventSerializer:
		return client, true
	}
	return Client{}, false
}

type publishSpan struct {
	start, end int
}

func (s publishSpan) batch(event jsonmodels.PublishEvent) jsonmodels.PublishEvent {
	split := len(event.Exposures)
	exposureStart, exposureEnd := s.start, s.end
	if exposureStart > split {
		exposureStart = split
	}
	if exposureEnd > split {
		exposureEnd = split
	}
	goalStart, goalEnd := s.start-exposureStart, s.end-exposureEnd
	event.Exposures = event.Exposures[exposureStart:exposureEnd:exposureEnd]
	event.Goals = event.Goals[goalStart:goalEnd:goalEnd]
	return event
}

type deferredEvents struct {
	exposures, goals, cursor int
}

func (d deferredEvents) ranges(split, total int) (fresh, previous []publishSpan) {
	if d.goals == 0 {
		fresh = []publishSpan{{d.exposures, total}}
	} else {
		fresh = []publishSpan{{d.exposures, split}, {split + d.goals, total}}
	}
	if d.exposures+d.goals == 0 {
		return fresh, nil
	}
	offset := d.cursor % (d.exposures + d.goals)
	if offset < d.exposures {
		previous = []publishSpan{{offset, d.exposures}, {split, split + d.goals}, {0, offset}}
	} else {
		pivot := split + offset - d.exposures
		previous = []publishSpan{{pivot, split + d.goals}, {0, d.exposures}, {split, pivot}}
	}
	return fresh, previous
}

type publishProgress struct {
	accepted []publishSpan
	deferred deferredEvents
}

func (progress publishProgress) pending(event jsonmodels.PublishEvent) ([]jsonmodels.Exposure, []jsonmodels.GoalAchievement) {
	if len(progress.accepted) == 0 {
		return event.Exposures, event.Goals
	}
	var exposures []jsonmodels.Exposure
	var goals []jsonmodels.GoalAchievement
	start := 0
	accepted := append([]publishSpan(nil), progress.accepted...)
	sort.Slice(accepted, func(i, j int) bool { return accepted[i].start < accepted[j].start })
	for _, span := range accepted {
		gap := publishSpan{start, span.start}.batch(event)
		exposures = append(exposures, gap.Exposures...)
		goals = append(goals, gap.Goals...)
		start = span.end
	}
	tail := publishSpan{start, len(event.Exposures) + len(event.Goals)}.batch(event)
	return append(exposures, tail.Exposures...), append(goals, tail.Goals...)
}

func batchEnd(event jsonmodels.PublishEvent, start, stop, limit, size int) (int, error) {
	end := start
	for end < stop && end-start < limit {
		var item interface{}
		if end < len(event.Exposures) {
			item = event.Exposures[end]
		} else {
			item = event.Goals[end-len(event.Exposures)]
		}
		encoded, err := json.Marshal(item)
		if err != nil {
			return 0, err
		}
		if end > start && end != len(event.Exposures) {
			size++
		}
		size += len(encoded)
		if size > publishTargetBytes && end > start {
			break
		}
		end++
		if size >= publishTargetBytes {
			break
		}
	}
	return end, nil
}

func (c Client) publishBatches(event jsonmodels.PublishEvent, progress *publishProgress) error {
	total := len(event.Exposures) + len(event.Goals)
	limit := publishMaxMessages
	if len(event.Units) > 0 {
		limit /= len(event.Units)
	}
	if limit < 1 {
		limit = 1
	}
	envelopeSize := 0
	if total > 1 {
		envelope, err := c.serializer_.Serialize(publishSpan{}.batch(event))
		if err != nil {
			return err
		}
		envelopeSize = len(envelope)
		if envelopeSize >= publishMaxBytes {
			return errors.New("publish metadata exceeds the collector size limit")
		}
	}

	var failure, remoteFailure error
	attempts := publishRecoveryAttempts
	batchLimit, rejected, successes := limit, 0, 0
	split := len(event.Exposures)
	fresh, previous := progress.deferred.ranges(split, total)
	for index, window := range append(fresh, previous...) {
		isDeferred := index >= len(fresh)
		for start := window.start; start < window.end; {
			end := start + 1
			if end < window.end && batchLimit > 1 {
				var err error
				end, err = batchEnd(event, start, window.end, batchLimit, envelopeSize)
				if err != nil {
					return err
				}
			}
			span := publishSpan{start, end}
			batch := span.batch(event)
			body, err := c.serializer_.Serialize(batch)
			if err != nil {
				return err
			}
			if end-start > 1 && len(body) > publishTargetBytes {
				batchLimit = (end - start + 1) / 2
				continue
			}
			if len(body) > publishMaxBytes {
				failure = errors.New("publish event exceeds the collector size limit")
			} else {
				if remoteFailure != nil {
					if attempts == 0 {
						return remoteFailure
					}
					attempts--
				}
				response, err := c.put(body)
				if err != nil {
					return err
				}
				if response.StatusCode()/100 == 2 {
					progress.accepted = append(progress.accepted, span)
					if isDeferred {
						progress.deferred.exposures -= len(batch.Exposures)
						progress.deferred.goals -= len(batch.Goals)
					}
					successes++
					if rejected > 0 {
						batchLimit = limit
					} else if successes >= 2 && window.end-end > 2*batchLimit {
						batchLimit *= 2
						if batchLimit > limit {
							batchLimit = limit
						}
					}
					rejected = 0
					start = end
					continue
				}
				if response.StatusCode() != http.StatusRequestEntityTooLarge {
					return errors.New(response.Status())
				}
				remoteFailure = errors.New(response.Status())
				successes = 0
				if end-start > 1 {
					batchLimit = (end - start + 1) / 2
					continue
				}
				failure = remoteFailure
				rejected++
			}
			if isDeferred {
				progress.deferred.cursor++
			} else if start < split {
				progress.deferred.exposures++
			} else {
				progress.deferred.goals++
			}
			if rejected >= publishMaxRejections {
				return failure
			}
			start = end
		}
	}
	return failure
}
