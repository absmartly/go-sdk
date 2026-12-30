package sdk

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/absmartly/go-sdk/sdk/jsonmodels"
)

const (
	publishTargetBytes   = 9 << 20
	publishMaxBytes      = 10 << 20
	publishMaxMessages   = 9000
	publishMaxRejections = 2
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

type publishProgress []publishSpan

func (accepted publishProgress) pending(event jsonmodels.PublishEvent) ([]jsonmodels.Exposure, []jsonmodels.GoalAchievement) {
	if len(accepted) == 0 {
		return event.Exposures, event.Goals
	}
	var exposures []jsonmodels.Exposure
	var goals []jsonmodels.GoalAchievement
	start := 0
	for _, span := range accepted {
		gap := publishSpan{start, span.start}.batch(event)
		exposures = append(exposures, gap.Exposures...)
		goals = append(goals, gap.Goals...)
		start = span.end
	}
	tail := publishSpan{start, len(event.Exposures) + len(event.Goals)}.batch(event)
	return append(exposures, tail.Exposures...), append(goals, tail.Goals...)
}

func batchEnd(event jsonmodels.PublishEvent, start, limit, size int) (int, error) {
	end := start
	for end < len(event.Exposures)+len(event.Goals) && end-start < limit {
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

func (c Client) publishBatches(event jsonmodels.PublishEvent, accepted *publishProgress) error {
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

	var failure error
	batchLimit, rejected := limit, 0
	for start := 0; start < total; {
		end := start + 1
		if start+1 < total && batchLimit > 1 {
			var err error
			end, err = batchEnd(event, start, batchLimit, envelopeSize)
			if err != nil {
				return err
			}
		}
		span := publishSpan{start, end}
		body, err := c.serializer_.Serialize(span.batch(event))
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
			response, err := c.put(body)
			if err != nil {
				return err
			}
			switch {
			case response.StatusCode()/100 == 2:
				*accepted = append(*accepted, span)
				if rejected > 0 {
					batchLimit = limit
				}
				rejected = 0
			case response.StatusCode() == http.StatusRequestEntityTooLarge:
				if end-start > 1 {
					batchLimit = (end - start + 1) / 2
					continue
				}
				failure = errors.New(response.Status())
				rejected++
				if rejected >= publishMaxRejections {
					return failure
				}
			default:
				return errors.New(response.Status())
			}
		}
		start = end
	}
	return failure
}
