package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/absmartly/go-sdk/sdk/future"
	"github.com/absmartly/go-sdk/sdk/jsonmodels"
	"github.com/go-resty/resty/v2"
)

type batchTransport struct {
	HTTPClient
	requests [][]string
	sizes    []int
	respond  func([]string) int
	inspect  func(jsonmodels.PublishEvent)
}

func (b *batchTransport) Put(url string, query, headers map[string]string, body []byte) *future.Future {
	var event jsonmodels.PublishEvent
	if err := json.Unmarshal(body, &event); err != nil {
		panic(err)
	}
	if b.inspect != nil {
		b.inspect(event)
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

type batchAmount struct{ Cents int }

func (a batchAmount) MarshalJSON() ([]byte, error) {
	return json.Marshal(fmt.Sprintf("%d.%02d", a.Cents/100, a.Cents%100))
}

type batchStatus int

func (batchStatus) MarshalText() ([]byte, error) {
	return []byte("paid"), nil
}

type batchCurrency string

type batchUUID [16]byte

func (id batchUUID) MarshalText() ([]byte, error) {
	return []byte(fmt.Sprintf("%x", id[:])), nil
}

func TestPublishBatchesTypedProperties(t *testing.T) {
	sku := "item"
	for _, value := range []interface{}{
		batchCurrency("EUR"), []int{1, 2}, map[string]float64{"total": 9.5},
		[]map[string]interface{}{{"sku": sku}}, struct{ SKU string }{sku}, &sku,
		time.Unix(1, 0).UTC(), time.Second, batchUUID{1}, batchAmount{1234}, batchStatus(1),
	} {
		t.Run(fmt.Sprintf("%T", value), func(t *testing.T) {
			ctx, transport := batchContext()
			for i := 0; i < 1000; i++ {
				ctx.Track("purchase", map[string]interface{}{"order": value})
			}
			if err := ctx.CloseWithError(); err != nil || len(transport.requests) != 1 || len(transport.requests[0]) != 1000 || ctx.GetPendingCount() != 0 {
				t.Fatalf("close: %v, requests %d, pending %d", err, len(transport.requests), ctx.GetPendingCount())
			}
		})
	}
}

type readerProperty struct {
	reader *strings.Reader
	calls  int
}

func (p *readerProperty) MarshalJSON() ([]byte, error) {
	p.calls++
	value, err := io.ReadAll(p.reader)
	if err != nil {
		return nil, err
	}
	return json.Marshal(string(value))
}

func TestPublishBatchesFirstEncoding(t *testing.T) {
	for _, split := range []bool{false, true} {
		t.Run(fmt.Sprintf("split=%t", split), func(t *testing.T) {
			ctx, transport := batchContext()
			detail := &readerProperty{reader: strings.NewReader("order-42")}
			source := &readerProperty{reader: strings.NewReader("checkout")}
			ctx.SetAttribute("source", source)
			ctx.Track("first", map[string]interface{}{"detail": detail})
			ctx.Track("second", nil)
			transport.respond = func(names []string) int {
				if split && len(names) > 1 {
					return 413
				}
				return 200
			}
			transport.inspect = func(event jsonmodels.PublishEvent) {
				if len(event.Attributes) != 1 || event.Attributes[0].Value != "checkout" {
					t.Errorf("wire attributes: %v", event.Attributes)
				}
				for _, goal := range event.Goals {
					if goal.Name == "first" && goal.Properties["detail"] != "order-42" {
						t.Errorf("wire detail: %v", goal.Properties["detail"])
					}
				}
			}
			want := [][]string{{"first", "second"}}
			if split {
				want = append(want, []string{"first"}, []string{"second"})
			}
			if err := ctx.Publish(); err != nil || ctx.GetPendingCount() != 0 || !reflect.DeepEqual(transport.requests, want) || detail.calls != 1 || source.calls != 1 {
				t.Fatalf("publish: %v, requests %v, detail calls %d, attribute calls %d", err, transport.requests, detail.calls, source.calls)
			}
		})
	}
}

func TestPublishBatchesAddressableEncoder(t *testing.T) {
	ctx, transport := batchContext()
	details := []readerProperty{{reader: strings.NewReader("order-42")}}
	ctx.Track("first", nil)
	ctx.Track("second", map[string]interface{}{"order": struct{ Details []readerProperty }{details}})
	transport.inspect = func(event jsonmodels.PublishEvent) {
		if len(event.Goals) != 2 || !reflect.DeepEqual(event.Goals[1].Properties["order"], map[string]interface{}{"Details": []interface{}{"order-42"}}) {
			t.Errorf("wire goals: %v", event.Goals)
		}
	}
	transport.respond = func(names []string) int { return 401 }
	if err := ctx.Publish(); err == nil || details[0].calls != 1 || !reflect.DeepEqual(transport.requests, [][]string{{"first", "second"}}) {
		t.Fatalf("first publish: %v, requests %v, calls %d", err, transport.requests, details[0].calls)
	}
	transport.respond = nil
	if err := ctx.Publish(); err != nil || details[0].calls != 1 || ctx.GetPendingCount() != 0 {
		t.Fatalf("retry: %v, calls %d, pending %d", err, details[0].calls, ctx.GetPendingCount())
	}
}

func TestPublishBatchesUnsentEncoding(t *testing.T) {
	ctx, transport := batchContext()
	detail := &readerProperty{reader: strings.NewReader("order-42")}
	later := &readerProperty{reader: strings.NewReader("later")}
	ctx.Track("large", map[string]interface{}{"value": strings.Repeat("x", (9<<20)-1024)})
	ctx.Track("next", map[string]interface{}{"detail": []interface{}{detail}, "padding": strings.Repeat("x", 1024)})
	ctx.Track("last", map[string]interface{}{"detail": later})
	transport.respond = func(names []string) int { return 401 }
	if err := ctx.Publish(); err == nil || ctx.GetPendingCount() != 3 || !reflect.DeepEqual(transport.requests, [][]string{{"large"}}) || detail.calls != 1 || later.calls != 0 {
		t.Fatalf("first publish: %v, requests %v, sizes %v, calls %d %d", err, transport.requests, transport.sizes, detail.calls, later.calls)
	}
	transport.respond = nil
	transport.inspect = func(event jsonmodels.PublishEvent) {
		for _, goal := range event.Goals {
			if goal.Name == "last" && goal.Properties["detail"] != "later" {
				t.Errorf("wire detail: %v", goal.Properties["detail"])
			}
			if goal.Name == "next" && !reflect.DeepEqual(goal.Properties["detail"], []interface{}{"order-42"}) {
				t.Errorf("wire detail: %v", goal.Properties["detail"])
			}
		}
	}
	if err := ctx.Publish(); err != nil || ctx.GetPendingCount() != 0 || !reflect.DeepEqual(transport.requests, [][]string{{"large"}, {"large"}, {"next", "last"}}) || detail.calls != 1 || later.calls != 1 {
		t.Fatalf("retry: %v, requests %v, calls %d %d", err, transport.requests, detail.calls, later.calls)
	}
}

type batchPropertyLog struct {
	properties []interface{}
}

func (l *batchPropertyLog) HandleEvent(_ Context, kind EventType, data interface{}) {
	if kind == Publish {
		for _, goal := range data.(jsonmodels.PublishEvent).Goals {
			l.properties = append(l.properties, goal.Properties["detail"])
		}
	}
}

func TestPublishBatchesRetainedEncoding(t *testing.T) {
	ctx, transport := batchContext()
	logger := &batchPropertyLog{}
	ctx.EventLogger_ = logger
	source := &readerProperty{reader: strings.NewReader("checkout")}
	ctx.SetAttribute("source", source)
	var values []*readerProperty
	track := func(s string) {
		value := &readerProperty{reader: strings.NewReader(s)}
		values = append(values, value)
		ctx.Track("purchase", map[string]interface{}{"detail": value})
	}
	track("first")
	track("rejected")
	track("last")
	var seen [][]string
	transport.inspect = func(event jsonmodels.PublishEvent) {
		if len(event.Attributes) == 0 || event.Attributes[0].Value != "checkout" {
			t.Errorf("wire attributes: %v", event.Attributes)
		}
		var details []string
		for _, goal := range event.Goals {
			details = append(details, fmt.Sprint(goal.Properties["detail"]))
		}
		seen = append(seen, details)
	}
	transport.respond = func(names []string) int {
		for _, v := range seen[len(seen)-1] {
			if v == "rejected" {
				return 413
			}
		}
		return 200
	}
	if err := ctx.Publish(); err == nil || ctx.GetPendingCount() != 1 {
		t.Fatalf("rejection: %v, pending %d, wire %v", err, ctx.GetPendingCount(), seen)
	}
	ctx.SetAttribute("new", "value")
	track("fourth")
	transport.respond = func([]string) int { return 401 }
	if err := ctx.Publish(); err == nil || ctx.GetPendingCount() != 2 {
		t.Fatalf("interrupted: %v, pending %d, wire %v", err, ctx.GetPendingCount(), seen)
	}
	transport.respond = nil
	if err := ctx.Publish(); err != nil || ctx.GetPendingCount() != 0 {
		t.Fatal(err, ctx.GetPendingCount())
	}
	want := [][]string{{"first", "rejected", "last"}, {"first", "rejected"}, {"first"}, {"rejected"}, {"last"}, {"rejected"}, {"rejected"}, {"fourth"}}
	wantLogged := []*readerProperty{values[0], values[2], values[1], values[3]}
	if !reflect.DeepEqual(seen, want) || source.calls != 1 || len(logger.properties) != len(wantLogged) {
		t.Fatalf("wire %v, source calls %d, logger %v", seen, source.calls, logger.properties)
	}
	for i, value := range wantLogged {
		if value.calls != 1 || logger.properties[i] != value {
			t.Fatalf("goal %d, calls %d, logger %v", i, value.calls, logger.properties)
		}
	}
}

func TestPublishBatchesOverlappingEncoding(t *testing.T) {
	ctx, transport := batchContext()
	wait, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	source := &readerProperty{reader: strings.NewReader("checkout")}
	ctx.SetAttribute("source", source)
	first := &readerProperty{reader: strings.NewReader("older")}
	second := &readerProperty{reader: strings.NewReader("newer")}
	ctx.Track("same", map[string]interface{}{"detail": first})
	started, release := make(chan struct{}), make(chan struct{})
	transport.respond = func([]string) int {
		close(started)
		select {
		case <-release:
			return 401
		case <-wait.Done():
			return 500
		}
	}
	op, err := ctx.PublishAsync()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-wait.Done():
		t.Fatal("first publish did not start")
	}
	transport.respond = func([]string) int { return 401 }
	ctx.SetAttribute("added", "new")
	ctx.Track("same", map[string]interface{}{"detail": second})
	if err := ctx.Publish(); err == nil {
		t.Fatal("expected second request to fail")
	}
	ctx.Track("same", map[string]interface{}{"detail": "fresh"})
	close(release)
	if _, err := op.Get(wait); err == nil || ctx.GetPendingCount() != 3 {
		t.Fatal(err, ctx.GetPendingCount())
	}
	var seen []interface{}
	transport.inspect = func(event jsonmodels.PublishEvent) {
		if len(seen) == 0 && (len(event.Attributes) != 2 || event.Attributes[0].Value != "checkout" || event.Attributes[1].Value != "new") {
			t.Errorf("retry attributes: %v", event.Attributes)
		}
		for _, goal := range event.Goals {
			seen = append(seen, goal.Properties["detail"])
		}
	}
	transport.respond = nil
	if err := ctx.Publish(); err != nil || ctx.GetPendingCount() != 0 || !reflect.DeepEqual(seen, []interface{}{"older", "newer", "fresh"}) || first.calls != 1 || second.calls != 1 {
		t.Fatalf("retry: %v, seen %v, calls %d %d", err, seen, first.calls, second.calls)
	}
	if source.calls != 1 {
		t.Fatalf("attribute calls: %d", source.calls)
	}
	ctx.Track("same", map[string]interface{}{"detail": "next"})
	if err := ctx.Publish(); err != nil || !reflect.DeepEqual(seen, []interface{}{"older", "newer", "fresh", "next"}) {
		t.Fatal(err, seen)
	}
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
	logger := &batchLog{}
	ctx.EventLogger_ = logger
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
	if !reflect.DeepEqual(logger.names, []string{"exposure", "a"}) {
		t.Fatal(logger.names)
	}
	if err := ctx.CloseWithError(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(logger.names, []string{"exposure", "a", "b", "c", "during"}) {
		t.Fatal(logger.names)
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

type batchLog struct {
	names   []string
	batches int
}

func (logger *batchLog) HandleEvent(_ Context, kind EventType, data interface{}) {
	if kind != Publish {
		return
	}
	event := data.(jsonmodels.PublishEvent)
	logger.batches++
	for _, item := range event.Exposures {
		logger.names = append(logger.names, item.Name)
	}
	for _, item := range event.Goals {
		logger.names = append(logger.names, item.Name)
	}
}

func TestPublishBatchesValueClientStopsOnUnauthorized(t *testing.T) {
	ctx, transport := batchContext()
	ctx.EventHandler_ = CreateDefaultContextEventHandler(CreateClient(ClientConfig{}, transport))
	logger := &batchLog{}
	ctx.EventLogger_ = logger
	for _, name := range []string{"a", "b", "c", "d"} {
		ctx.Track(name, nil)
	}
	transport.respond = func(names []string) int {
		if len(names) > 2 {
			return 413
		}
		if len(transport.requests) == 2 {
			return 401
		}
		return 200
	}
	if err := ctx.Publish(); err == nil || !strings.Contains(err.Error(), "401") || ctx.GetPendingCount() != 4 || len(transport.requests) != 2 || logger.batches != 0 {
		t.Fatalf("error %v, pending %d, requests %v, accepted %v", err, ctx.GetPendingCount(), transport.requests, logger.names)
	}
	if err := ctx.Publish(); err != nil || logger.batches != 2 || !reflect.DeepEqual(logger.names, []string{"a", "b", "c", "d"}) {
		t.Fatalf("error %v, batches %d, accepted %v", err, logger.batches, logger.names)
	}
}

func TestPublishBatchesRepeatedRejections(t *testing.T) {
	ctx, transport := batchContext()
	logger := &batchLog{}
	ctx.EventLogger_ = logger
	transport.respond = func(names []string) int {
		for _, name := range names {
			if strings.HasPrefix(name, "bad") {
				return 413
			}
		}
		return 200
	}
	ctx.GetTreatment("bad1")
	ctx.GetTreatment("ok1")
	ctx.Track("bad2", nil)
	ctx.Track("ok2", nil)
	if err := ctx.Publish(); err == nil || !reflect.DeepEqual(logger.names, []string{"ok1", "ok2"}) {
		t.Fatalf("publish: %v, accepted %v", err, logger.names)
	}
	for i := 0; i < 3; i++ {
		ctx.GetTreatment(fmt.Sprintf("exp%d", i))
		ctx.Track(fmt.Sprintf("goal%d", i), nil)
		if err := ctx.Publish(); err == nil || ctx.GetPendingCount() != 2 {
			t.Fatalf("publish: %v, pending %d", err, ctx.GetPendingCount())
		}
	}
	transport.respond = nil
	if err := ctx.Publish(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(logger.names, []string{"ok1", "ok2", "exp0", "goal0", "exp1", "goal1", "exp2", "goal2", "bad2", "bad1"}) {
		t.Fatal(logger.names)
	}
}

func TestPublishBatchesRecoveryBudget(t *testing.T) {
	ctx, transport := batchContext()
	var delivered []string
	var names []string
	for i := 0; i < 1000; i++ {
		name := fmt.Sprint(i)
		names = append(names, name)
		ctx.Track(name, nil)
	}
	transport.respond = func(batch []string) int {
		for _, name := range batch {
			if name[len(name)-1]%2 == 0 {
				return 413
			}
		}
		delivered = append(delivered, batch...)
		return 200
	}
	if err := ctx.Publish(); err == nil || len(transport.requests) > 33 || len(delivered) == 0 || int(ctx.GetPendingCount()) != 1000-len(delivered) {
		t.Fatalf("publish: %v, requests %d, accepted %d, pending %d", err, len(transport.requests), len(delivered), ctx.GetPendingCount())
	}
	transport.respond = func(batch []string) int { delivered = append(delivered, batch...); return 200 }
	if err := ctx.Publish(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(delivered)
	sort.Strings(names)
	if !reflect.DeepEqual(delivered, names) {
		t.Fatal("delivery did not cover the queue exactly once")
	}
}

func TestPublishBatchesSingletonOnlyRecovery(t *testing.T) {
	ctx, transport := batchContext()
	var delivered, want []string
	transport.respond = func(batch []string) int {
		if len(batch) > 1 {
			return 413
		}
		delivered = append(delivered, batch...)
		return 200
	}
	for round, first := range []string{"exp", "goal", "exp", "goal"} {
		for i := 0; i < 63; i++ {
			name := fmt.Sprintf("exp%d-%d", round, i)
			ctx.GetTreatment(name)
			want = append(want, name)
		}
		if round == 0 {
			ctx.Track("goal", nil)
			want = append(want, "goal")
		}
		if round >= 2 {
			for i := 0; i < 63; i++ {
				name := fmt.Sprintf("goal%d-%d", round, i)
				ctx.Track(name, nil)
				want = append(want, name)
			}
		}
		before := len(transport.requests)
		accepted := len(delivered)
		if err := ctx.Publish(); err == nil || !strings.Contains(err.Error(), "413") {
			t.Fatalf("round %d: expected 413, got %v", round, err)
		}
		if round == 0 && !reflect.DeepEqual(transport.requests[0], want) {
			t.Fatalf("unexpected first request: %v", transport.requests[0])
		}
		if attempts := len(transport.requests) - before; attempts > 33 || int(ctx.GetPendingCount())+len(delivered) != len(want) {
			t.Fatalf("round %d: requests %d, accepted %d, pending %d", round, attempts, len(delivered), ctx.GetPendingCount())
		}
		if accepted == len(delivered) || !strings.HasPrefix(delivered[accepted], first) {
			t.Errorf("round %d: expected %s progress, delivered %v", round, first, delivered[accepted:])
		}
	}
	transport.respond = func(batch []string) int { delivered = append(delivered, batch...); return 200 }
	if err := ctx.Publish(); err != nil || ctx.GetPendingCount() != 0 {
		t.Fatalf("drain: %v, pending %d", err, ctx.GetPendingCount())
	}
	sort.Strings(delivered)
	sort.Strings(want)
	if !reflect.DeepEqual(delivered, want) {
		t.Fatal("delivery did not cover the queue exactly once")
	}
}

func TestPublishBatchesGrowAfterLargePair(t *testing.T) {
	ctx, transport := batchContext()
	ctx.Track("big1", nil)
	ctx.Track("big2", nil)
	for i := 0; i < 2500; i++ {
		ctx.Track(fmt.Sprint(i), nil)
	}
	transport.respond = func(batch []string) int {
		if len(batch) > 1 && batch[0] == "big1" {
			return 413
		}
		return 200
	}
	if err := ctx.Publish(); err != nil || len(transport.requests) > 33 || ctx.GetPendingCount() != 0 {
		t.Fatalf("publish: %v, requests %d, pending %d", err, len(transport.requests), ctx.GetPendingCount())
	}
}

func TestPublishBatchesAdjacentRejections(t *testing.T) {
	for _, exposures := range []bool{false, true} {
		ctx, transport := batchContext()
		var delivered []string
		transport.respond = func(names []string) int {
			for _, name := range names {
				if strings.HasPrefix(name, "bad") {
					return 413
				}
			}
			delivered = append(delivered, names...)
			return 200
		}
		for _, name := range []string{"bad1", "bad2", "tail"} {
			if exposures {
				ctx.GetTreatment(name)
			} else {
				ctx.Track(name, nil)
			}
		}
		for i := 0; i < 3; i++ {
			ctx.Track(fmt.Sprintf("fresh%d", i), nil)
			if err := ctx.Publish(); err == nil {
				t.Fatal("expected rejection")
			}
			if i == 1 && ctx.GetPendingCount() != 2 {
				t.Fatalf("exposures %v: untried tail still pending after two publishes", exposures)
			}
		}
		want := []string{"tail", "fresh0", "fresh1", "fresh2"}
		if exposures {
			want = []string{"fresh0", "fresh1", "tail", "fresh2"}
		}
		if ctx.GetPendingCount() != 2 || !reflect.DeepEqual(delivered, want) {
			t.Fatalf("exposures %v: pending %d, delivered %v", exposures, ctx.GetPendingCount(), delivered)
		}
	}
}

func TestPublishBatchesNoBudgetBeforeRejection(t *testing.T) {
	ctx, transport := batchContext()
	for i := 0; i < 300; i++ {
		ctx.Units_[fmt.Sprint(i)] = "unit"
	}
	for i := 0; i < 1000; i++ {
		ctx.Track(fmt.Sprint(i), nil)
	}
	if err := ctx.Publish(); err != nil || len(transport.requests) <= 33 || ctx.GetPendingCount() != 0 {
		t.Fatalf("publish: %v, requests %d, pending %d", err, len(transport.requests), ctx.GetPendingCount())
	}
}

func TestPublishBatchesInterruptedDeferredRetry(t *testing.T) {
	ctx, transport := batchContext()
	logger := &batchLog{}
	ctx.EventLogger_ = logger
	transport.respond = func(names []string) int {
		for _, name := range names {
			if strings.HasPrefix(name, "bad") {
				return 413
			}
		}
		return 200
	}
	for i := 0; i < 4; i++ {
		ctx.Track(fmt.Sprintf("bad%d", i), nil)
		ctx.Track(fmt.Sprintf("ok%d", i), nil)
	}
	for i := 0; i < 3; i++ {
		if i == 2 {
			ctx.Track("fresh", nil)
		}
		if err := ctx.Publish(); err == nil || ctx.GetPendingCount() != 4 {
			t.Fatalf("flush %d: error %v, pending %d, accepted %v", i, err, ctx.GetPendingCount(), logger.names)
		}
	}
	transport.respond = nil
	if err := ctx.Publish(); err != nil || ctx.GetPendingCount() != 0 {
		t.Fatalf("error %v, pending %d", err, ctx.GetPendingCount())
	}
	if len(logger.names) != 9 {
		t.Fatal(logger.names)
	}
	sort.Strings(logger.names[5:])
	if !reflect.DeepEqual(logger.names, []string{"ok0", "ok1", "ok2", "ok3", "fresh", "bad0", "bad1", "bad2", "bad3"}) {
		t.Fatal(logger.names)
	}
}

func TestPublishBatchesRecoveredDeferredEvent(t *testing.T) {
	for _, kind := range []string{"goals", "exposures", "mixed"} {
		ctx, transport := batchContext()
		logger := &batchLog{}
		ctx.EventLogger_ = logger
		transport.respond = func(names []string) int { return 413 }
		if kind == "mixed" {
			ctx.Track("recover", nil)
		} else if kind == "exposures" {
			ctx.GetTreatment("bad1")
			ctx.GetTreatment("bad2")
		} else {
			ctx.Track("bad1", nil)
			ctx.Track("bad2", nil)
		}
		if err := ctx.Publish(); err == nil {
			t.Fatal("expected rejection")
		}
		if kind == "mixed" {
			ctx.GetTreatment("bad1")
			ctx.GetTreatment("bad2")
		} else if kind == "exposures" {
			ctx.GetTreatment("recover")
		} else {
			ctx.Track("recover", nil)
		}
		if err := ctx.Publish(); err == nil || ctx.GetPendingCount() != 3 {
			t.Fatalf("error %v, pending %d", err, ctx.GetPendingCount())
		}
		transport.respond = func(names []string) int {
			if len(names) == 1 && names[0] == "recover" {
				return 200
			}
			return 413
		}
		for i := 0; i < 3; i++ {
			if err := ctx.Publish(); err == nil {
				t.Fatal("expected rejection")
			}
		}
		if ctx.GetPendingCount() != 2 || !reflect.DeepEqual(logger.names, []string{"recover"}) {
			t.Errorf("%s: pending %d, accepted %v", kind, ctx.GetPendingCount(), logger.names)
		}
	}
}

func TestPublishBatchesRecoveredEventDuringContinuousRejections(t *testing.T) {
	for _, scenario := range []struct{ recoverExposure, rejectExposures bool }{{false, false}, {false, true}, {true, false}} {
		for delay := 0; delay < 4; delay++ {
			ctx, transport := batchContext()
			logger := &batchLog{}
			ctx.EventLogger_ = logger
			transport.respond = func(names []string) int { return 413 }
			if scenario.recoverExposure {
				ctx.GetTreatment("recover")
			} else {
				ctx.Track("recover", nil)
			}
			if err := ctx.Publish(); err == nil {
				t.Fatal("expected rejection")
			}
			var i int
			transport.respond = func(names []string) int {
				for _, name := range names {
					if strings.HasPrefix(name, "bad") || (name == "recover" && i < delay) {
						return 413
					}
				}
				return 200
			}
			want := []string{"recover"}
			for i = 0; i < 12; i++ {
				want = append(want, fmt.Sprintf("fresh%d", i))
				ctx.Track(fmt.Sprintf("fresh%d", i), nil)
				for j := 0; j < 2; j++ {
					name := fmt.Sprintf("bad%d-%d", i, j)
					if scenario.rejectExposures {
						ctx.GetTreatment(name)
					} else {
						ctx.Track(name, nil)
					}
				}
				if err := ctx.Publish(); err == nil {
					t.Fatal("expected rejection")
				}
			}
			sort.Strings(logger.names)
			sort.Strings(want)
			if ctx.GetPendingCount() != 24 || !reflect.DeepEqual(logger.names, want) {
				t.Errorf("delay %d, scenario %+v: pending %d, accepted %v", delay, scenario, ctx.GetPendingCount(), logger.names)
			}
		}
	}
}

func TestPublishBatchesPartialDeferredRecovery(t *testing.T) {
	ctx, transport := batchContext()
	logger := &batchLog{}
	ctx.EventLogger_ = logger
	rejected := map[string]bool{"exposure": true, "goal": true}
	transport.respond = func(names []string) int {
		for _, name := range names {
			if rejected[name] {
				return 413
			}
		}
		return 200
	}
	ctx.GetTreatment("exposure")
	if err := ctx.Publish(); err == nil {
		t.Fatal("expected rejection")
	}
	ctx.Track("goal", nil)
	if err := ctx.Publish(); err == nil {
		t.Fatal("expected rejection")
	}
	delete(rejected, "exposure")
	if err := ctx.Publish(); err == nil || ctx.GetPendingCount() != 1 || !reflect.DeepEqual(logger.names, []string{"exposure"}) {
		t.Fatalf("error %v, pending %d, accepted %v", err, ctx.GetPendingCount(), logger.names)
	}
	ctx.Track("new1", nil)
	ctx.Track("new2", nil)
	if err := ctx.Publish(); err == nil {
		t.Fatal("expected rejection")
	}
	delete(rejected, "goal")
	if err := ctx.Publish(); err != nil || !reflect.DeepEqual(logger.names, []string{"exposure", "new1", "new2", "goal"}) {
		t.Fatalf("error %v, accepted %v", err, logger.names)
	}
}

func TestPublishBatchesOverlappingRecovery(t *testing.T) {
	for _, scenario := range []struct{ recoverExposure, rejectExposures bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		for _, order := range []string{"olderFirst", "newerFirst", "interleaved"} {
			t.Run(fmt.Sprintf("recoverExposure=%t/rejectExposures=%t/%s", scenario.recoverExposure, scenario.rejectExposures, order), func(t *testing.T) {
				ctx, transport := batchContext()
				wait, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if scenario.recoverExposure {
					ctx.GetTreatment("recover")
				} else {
					ctx.Track("recover", nil)
				}
				transport.respond = func([]string) int { return 413 }
				if err := ctx.Publish(); err == nil {
					t.Fatal("expected rejection")
				}
				want := []string{"recover"}
				var accepted []string
				recovered := false
				respond := func(names []string) int {
					for _, name := range names {
						if strings.HasPrefix(name, "bad") || name == "recover" && !recovered {
							return 413
						}
					}
					accepted = append(accepted, names...)
					return 200
				}
				publishes := 0
				start := func() func() {
					publishes++
					for _, prefix := range []string{"fresh", "badA", "badB"} {
						name := fmt.Sprintf("%s%d", prefix, publishes)
						want = append(want, name)
						if scenario.rejectExposures {
							ctx.GetTreatment(name)
						} else {
							ctx.Track(name, nil)
						}
					}
					started, release := make(chan struct{}), make(chan struct{})
					transport.respond = func(names []string) int {
						transport.respond = respond
						close(started)
						select {
						case <-release:
							return respond(names)
						case <-wait.Done():
							return 500
						}
					}
					result, err := ctx.PublishAsync()
					if err != nil {
						t.Fatal(err)
					}
					select {
					case <-started:
					case <-wait.Done():
						t.Fatal("overlapping publish did not start")
					}
					return func() {
						before := len(transport.requests)
						close(release)
						_, err := result.Get(wait)
						if err == nil || !strings.Contains(err.Error(), "413") {
							t.Fatalf("expected rejection, got %v", err)
						}
						if attempts := 1 + len(transport.requests) - before; attempts > 33 {
							t.Fatalf("publish made %d attempts", attempts)
						}
					}
				}
				for i := 0; i < 16; i++ {
					recovered = i > 0
					first, second := start(), start()
					switch order {
					case "olderFirst":
						first()
						second()
					case "newerFirst":
						second()
						first()
					case "interleaved":
						second()
						third := start()
						first()
						third()
					}
					if int(ctx.GetPendingCount())+len(accepted) != len(want) {
						t.Fatalf("round %d: pending %d, accepted %v", i, ctx.GetPendingCount(), accepted)
					}
				}
				if len(accepted) != publishes+1 {
					t.Errorf("before final drain: accepted %v", accepted)
				}
				transport.respond = func(names []string) int { accepted = append(accepted, names...); return 200 }
				if err := ctx.Publish(); err != nil || ctx.GetPendingCount() != 0 {
					t.Fatalf("final drain: %v, pending %d", err, ctx.GetPendingCount())
				}
				sort.Strings(want)
				sort.Strings(accepted)
				if !reflect.DeepEqual(accepted, want) {
					t.Fatalf("accepted %v, want %v", accepted, want)
				}
			})
		}
	}
}
