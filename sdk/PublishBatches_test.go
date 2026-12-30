package sdk

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/absmartly/go-sdk/sdk/future"
	"github.com/absmartly/go-sdk/sdk/jsonmodels"
	"github.com/go-resty/resty/v2"
)

type batchTransport struct {
	HTTPClient
	requests [][]string
	sizes    []int
	respond  func([]string) int
}

func (b *batchTransport) Put(url string, query, headers map[string]string, body []byte) *future.Future {
	var event jsonmodels.PublishEvent
	if err := json.Unmarshal(body, &event); err != nil {
		panic(err)
	}
	var names []string
	for _, exposure := range event.Exposures {
		names = append(names, exposure.Name)
	}
	for _, goal := range event.Goals {
		names = append(names, goal.Name)
	}
	b.requests = append(b.requests, names)
	b.sizes = append(b.sizes, len(body))
	code := 200
	if b.respond != nil {
		code = b.respond(names)
	}
	response := &resty.Response{RawResponse: &http.Response{StatusCode: code, Status: fmt.Sprintf("%d %s", code, http.StatusText(code))}}
	f, done := future.New()
	done(response.SetBody([]byte("<html></html>")), nil)
	return f
}

func batchContext() (*Context, *batchTransport) {
	transport := &batchTransport{}
	client := CreateClient(ClientConfig{}, transport)
	sdk := Create(ABSmartlyConfig{Client_: &client})
	config := CreateDefaultContextConfig()
	config.Units_ = map[string]string{"user": "a", "session": "b"}
	config.PublishDelay_, config.RefreshInterval_ = -1, 0
	return sdk.CreateContextWith(config, jsonmodels.ContextData{Experiments: []jsonmodels.Experiment{}}), transport
}

func TestPublishBatchesOutage(t *testing.T) {
	ctx, transport := batchContext()
	transport.respond = func(names []string) int {
		if len(transport.requests) == 1 {
			return 401
		}
		if transport.sizes[len(transport.sizes)-1] > 10<<20 {
			return 413
		}
		return 200
	}
	properties := map[string]interface{}{"value": strings.Repeat("😄", 1350000)}
	ctx.Track("first", properties)
	if err := ctx.Publish(); err == nil || ctx.GetPendingCount() != 1 {
		t.Fatalf("first publish: %v", err)
	}
	ctx.Track("second", properties)
	if err := ctx.Publish(); err != nil || ctx.GetPendingCount() != 0 {
		t.Fatalf("recovery: %v, wire sizes %v, pending %d", err, transport.sizes, ctx.GetPendingCount())
	}
	if !reflect.DeepEqual(transport.requests, [][]string{{"first"}, {"first"}, {"second"}}) {
		t.Fatal(transport.requests)
	}
}

func TestPublishBatchesPartialFailure(t *testing.T) {
	ctx, transport := batchContext()
	ctx.GetTreatment("exposure")
	for _, name := range []string{"a", "b", "c"} {
		ctx.Track(name, nil)
	}
	transport.respond = func(names []string) int {
		switch len(transport.requests) {
		case 1:
			return 413
		case 3:
			ctx.Track("during", nil)
			return 401
		}
		return 200
	}
	if err := ctx.Publish(); err == nil || !strings.Contains(err.Error(), "401") || ctx.GetPendingCount() != 3 {
		t.Fatalf("publish: %v, pending %d", err, ctx.GetPendingCount())
	}
	if err := ctx.CloseWithError(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(transport.requests, [][]string{{"exposure", "a", "b", "c"}, {"exposure", "a"}, {"b", "c"}, {"b", "c", "during"}}) {
		t.Fatal(transport.requests)
	}
}

func TestPublishBatchesFanout(t *testing.T) {
	ctx, transport := batchContext()
	for i := 0; i < 4501; i++ {
		ctx.Track(fmt.Sprint(i), nil)
	}
	if err := ctx.CloseWithError(); err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 2 || len(transport.requests[0]) != 4500 || !reflect.DeepEqual(transport.requests[1], []string{"4500"}) {
		t.Fatal(transport.sizes)
	}
}

func TestPublishBatchesLocalLimits(t *testing.T) {
	ctx, transport := batchContext()
	ctx.Track("edge", map[string]interface{}{"value": ""})
	if err := ctx.Publish(); err != nil {
		t.Fatal(err)
	}
	overhead := transport.sizes[0]
	ctx.Track("edge", map[string]interface{}{"value": strings.Repeat("x", (10<<20)-overhead)})
	ctx.Track("edge", map[string]interface{}{"value": strings.Repeat("x", (10<<20)-overhead+1)})
	ctx.Track("ok", nil)
	if err := ctx.CloseWithError(); err == nil || ctx.GetPendingCount() != 1 {
		t.Fatalf("close: %v, pending %d", err, ctx.GetPendingCount())
	}
	if !reflect.DeepEqual(transport.requests, [][]string{{"edge"}, {"edge"}, {"ok"}}) || transport.sizes[1] != 10<<20 {
		t.Fatal(transport.requests, transport.sizes)
	}
	if err := ctx.Publish(); err == nil || len(transport.requests) != 3 {
		t.Fatalf("oversized retry: %v, sizes %v", err, transport.sizes)
	}
}

func TestPublishBatchesTargetIncludesMetadata(t *testing.T) {
	ctx, transport := batchContext()
	ctx.SetAttribute("value", strings.Repeat("x", 1<<20))
	for _, name := range []string{"a", "b"} {
		ctx.Track(name, map[string]interface{}{"value": strings.Repeat("x", 4<<20)})
	}
	if err := ctx.Publish(); err != nil || !reflect.DeepEqual(transport.requests, [][]string{{"a"}, {"b"}}) {
		t.Fatalf("publish: %v, sizes %v", err, transport.sizes)
	}
	for _, size := range transport.sizes {
		if size <= 5<<20 || size > 9<<20 {
			t.Fatal(transport.sizes)
		}
	}
}

func TestPublishBatchesRejectedSingle(t *testing.T) {
	ctx, transport := batchContext()
	for _, name := range []string{"a", "bad", "c", "d"} {
		ctx.Track(name, nil)
	}
	transport.respond = func(names []string) int {
		for _, name := range names {
			if name == "bad" {
				return 413
			}
		}
		return 200
	}
	if err := ctx.Publish(); err == nil || ctx.GetPendingCount() != 1 {
		t.Fatalf("publish: %v, pending %d", err, ctx.GetPendingCount())
	}
	transport.respond = nil
	if err := ctx.Publish(); err != nil || ctx.GetPendingCount() != 0 {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(transport.requests, [][]string{{"a", "bad", "c", "d"}, {"a", "bad"}, {"a"}, {"bad"}, {"c"}, {"d"}, {"bad"}}) {
		t.Fatal(transport.requests)
	}
}

func TestPublishBatchesBoundedRejection(t *testing.T) {
	ctx, transport := batchContext()
	for i := 0; i < 64; i++ {
		ctx.Track(fmt.Sprint(i), nil)
	}
	transport.respond = func(names []string) int { return 413 }
	if err := ctx.Publish(); err == nil || ctx.GetPendingCount() != 64 || len(transport.requests) != 8 {
		t.Fatalf("publish: %v, pending %d, attempts %d", err, ctx.GetPendingCount(), len(transport.requests))
	}
}

func TestPublishBatchesReuseServerLimit(t *testing.T) {
	ctx, transport := batchContext()
	for i := 0; i < 16; i++ {
		ctx.Track(fmt.Sprint(i), nil)
	}
	transport.respond = func(names []string) int {
		if len(names) > 4 {
			return 413
		}
		return 200
	}
	if err := ctx.Publish(); err != nil || ctx.GetPendingCount() != 0 {
		t.Fatal(err)
	}
	var sizes []int
	for _, names := range transport.requests {
		sizes = append(sizes, len(names))
	}
	if !reflect.DeepEqual(sizes, []int{16, 8, 4, 4, 4, 4}) {
		t.Fatal(sizes)
	}
}

type customBatchSerializer struct{ DefaultContextEventSerializer }

func TestPublishBatchesCustomSerializer(t *testing.T) {
	ctx, transport := batchContext()
	client := CreateClient(ClientConfig{Serializer_: customBatchSerializer{}}, transport)
	ctx.EventHandler_ = CreateDefaultContextEventHandler(client)
	transport.respond = func(names []string) int { return 413 }
	ctx.Track("a", nil)
	ctx.Track("b", nil)
	if err := ctx.Publish(); err == nil || ctx.GetPendingCount() != 2 || len(transport.requests) != 1 {
		t.Fatalf("publish: %v, requests %v", err, transport.requests)
	}
}

func TestPublishBatchesRecoveryPartitions(t *testing.T) {
	for rejected := 0; rejected < 32; rejected++ {
		ctx, transport := batchContext()
		ctx.GetTreatment("0")
		ctx.GetTreatment("1")
		for i := 2; i < 5; i++ {
			ctx.Track(fmt.Sprint(i), nil)
		}
		var delivered []string
		transport.respond = func(names []string) int {
			for _, name := range names {
				if rejected&(1<<(name[0]-'0')) != 0 {
					return 413
				}
			}
			delivered = append(delivered, names...)
			return 200
		}
		err := ctx.Publish()
		if (err == nil) != (rejected == 0) || int(ctx.GetPendingCount()) != 5-len(delivered) {
			t.Fatalf("mask %d: error %v, accepted %v, pending %d", rejected, err, delivered, ctx.GetPendingCount())
		}
		transport.respond = func(names []string) int {
			delivered = append(delivered, names...)
			return 200
		}
		if err := ctx.Publish(); err != nil || ctx.GetPendingCount() != 0 {
			t.Fatal(err)
		}
		sort.Strings(delivered)
		if !reflect.DeepEqual(delivered, []string{"0", "1", "2", "3", "4"}) {
			t.Fatalf("mask %d: %v", rejected, delivered)
		}
	}
}
