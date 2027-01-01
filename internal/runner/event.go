package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ruth-tirusew/sleuth/internal/flow"
	"github.com/ruth-tirusew/sleuth/internal/report"
)

const (
	defaultEventTimeout = 30 * time.Second
	brokerTimeout       = 10 * time.Second
)

type topicKey struct{ connection, topic string }

// topicStart is where a topic ended when the run began. partitions is nil if the topic did not
// exist yet: everything in it is then new. err is kept for the node that needs the topic, so an
// unreachable broker fails that step and not the whole run.
type topicStart struct {
	partitions map[int32]kgo.Offset
	err        error
}

// recordTopicStarts notes the end of every topic the flow (subflows included) waits on, before
// any node runs. An event published by an early request is then found however late its event
// node starts, and events from before the run never match.
func recordTopicStarts(ctx context.Context, env *EnvConfig, f *flow.Flow) map[topicKey]topicStart {
	topics := map[string][]string{}
	starts := map[topicKey]topicStart{}
	var walk func(f *flow.Flow)
	walk = func(f *flow.Flow) {
		for _, n := range f.Nodes {
			if n.Event != nil {
				k := topicKey{n.Event.Connection, n.Event.Topic}
				if _, seen := starts[k]; !seen {
					starts[k] = topicStart{}
					topics[k.connection] = append(topics[k.connection], k.topic)
				}
			}
			if n.Sub != nil {
				walk(n.Sub)
			}
		}
	}
	walk(f)
	for connection, names := range topics {
		ends, err := topicEnds(ctx, env, connection, names)
		for _, topic := range names {
			s := topicStart{err: err}
			for p, o := range ends[topic] {
				if errors.Is(o.Err, kerr.UnknownTopicOrPartition) {
					continue
				}
				if o.Err != nil {
					s.err = brokerErr(o.Err)
					break
				}
				if s.partitions == nil {
					s.partitions = map[int32]kgo.Offset{}
				}
				s.partitions[p] = kgo.NewOffset().At(o.Offset)
			}
			starts[topicKey{connection, topic}] = s
		}
	}
	return starts
}

func topicEnds(ctx context.Context, env *EnvConfig, connection string, topics []string) (kadm.ListedOffsets, error) {
	cl, err := kafkaClient(env, connection)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(ctx, brokerTimeout)
	defer cancel()
	ends, err := kadm.NewClient(cl).ListEndOffsets(ctx, topics...)
	if err != nil {
		return nil, brokerErr(err)
	}
	return ends, nil
}

func kafkaClient(env *EnvConfig, connection string, opts ...kgo.Opt) (*kgo.Client, error) {
	brokers, err := env.BrokerAddresses(connection)
	if err != nil {
		return nil, specErr(err)
	}
	cl, err := kgo.NewClient(append(opts, kgo.SeedBrokers(brokers...))...)
	if err != nil {
		return nil, specErr(fmt.Errorf("brokers.%s: %w", connection, err))
	}
	return cl, nil
}

// brokerErr classifies a failure as dbErr does: refused by Kafka is a flow or access problem,
// anything else means there was no usable answer.
func brokerErr(err error) error {
	var ke *kerr.Error
	if errors.As(err, &ke) && !ke.Retriable {
		return specErr(fmt.Errorf("kafka: %w", err))
	}
	return transportErr(fmt.Errorf("kafka: %w", err))
}

// execEvent waits for the first event, published since the run began, that satisfies every
// match entry. It reads without a consumer group and commits nothing, so it never takes an
// event from a real consumer.
func execEvent(ctx *Context, env *EnvConfig, starts map[topicKey]topicStart, n flow.Node, step *report.Step) (map[string]any, error) {
	e := n.Event
	step.Event = &report.EventResult{Connection: e.Connection, Topic: e.Topic}
	match := map[string]any{}
	for path, v := range e.Match {
		r, err := ctx.Render(v)
		if err != nil {
			return nil, specErr(fmt.Errorf("event.match %q: %w", path, err))
		}
		match[path] = r
	}
	step.Event.Match = match
	timeout := defaultEventTimeout
	if e.Timeout != "" {
		var err error
		if timeout, err = time.ParseDuration(e.Timeout); err != nil {
			return nil, specErr(err)
		}
	}
	start := starts[topicKey{e.Connection, e.Topic}]
	if start.err != nil {
		return nil, start.err
	}

	// Aborted transactions are skipped: a real consumer should not act on those either.
	opts := []kgo.Opt{kgo.FetchIsolationLevel(kgo.ReadCommitted())}
	if start.partitions != nil {
		opts = append(opts, kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{e.Topic: start.partitions}))
	} else { // the topic may appear while we wait, so look for it often
		opts = append(opts, kgo.ConsumeTopics(e.Topic), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
			kgo.MetadataMinAge(250*time.Millisecond), kgo.MetadataMaxAge(time.Second))
	}
	cl, err := kafkaClient(env, e.Connection, opts...)
	if err != nil {
		return nil, err
	}
	defer cl.Close()

	event, err := findEvent(ctx.runCtx(), cl, match, timeout, step.Event)
	if err != nil {
		return nil, err
	}
	step.Event.Event = event
	out := map[string]any{}
	for name, path := range e.Extract {
		v, ok := lookup(event, path)
		if !ok {
			return nil, assertErr(fmt.Errorf("extract %q: path %q not found in the event", name, path))
		}
		out[name] = v
	}
	step.Output = out

	result := map[string]any{"event": event, "out": out}
	ctx.SetNode(n.ID, result) // assertions read nodes.<id>.event
	checks, failed, err := evalChecks(ctx, n.Assert)
	step.Checks = checks
	if err != nil {
		return nil, err
	}
	if failed > 0 {
		return nil, assertErr(fmt.Errorf("%d assertion(s) failed on the matched event", failed))
	}
	return result, nil
}

func findEvent(ctx context.Context, cl *kgo.Client, match map[string]any, timeout time.Duration, ev *report.EventResult) (map[string]any, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		fetches := cl.PollFetches(cctx)
		for it := fetches.RecordIter(); !it.Done(); {
			event := eventData(it.Next())
			ev.Seen++
			if matches(event, match) {
				return event, nil
			}
		}
		if cctx.Err() != nil {
			break
		}
		for _, fe := range fetches.Errors() {
			if !errors.Is(fe.Err, kerr.UnknownTopicOrPartition) { // not created yet: keep waiting
				return nil, brokerErr(fe.Err)
			}
		}
	}
	// A broker that went away looks like silence, so ask before blaming the system under test.
	pctx, cancelPing := context.WithTimeout(ctx, 2*time.Second)
	defer cancelPing()
	if err := cl.Ping(pctx); err != nil {
		return nil, brokerErr(err)
	}
	return nil, timeoutErr(fmt.Errorf("no matching event within %s (%d other event(s) arrived since the run began)", timeout, ev.Seen))
}

// eventData is what match, extract and assertions read. value is absent if it is not JSON.
func eventData(r *kgo.Record) map[string]any {
	headers := map[string]any{}
	for _, h := range r.Headers {
		headers[h.Key] = string(h.Value)
	}
	event := map[string]any{
		"key": string(r.Key), "headers": headers,
		"partition": float64(r.Partition), "offset": float64(r.Offset),
	}
	if v, err := decodeJSON(r.Value); err == nil { // numbers stay exact (json.Number)
		event["value"] = v
	}
	return event
}

func matches(event, match map[string]any) bool {
	for path, want := range match {
		got, ok := lookup(event, path)
		if !ok || !valuesEqual(want, got) {
			return false
		}
	}
	return true
}

// BrokerAddresses expands and returns the host:port list of a named Kafka connection.
func (c *EnvConfig) BrokerAddresses(name string) ([]string, error) {
	raw, ok := c.Brokers[name]
	if !ok {
		return nil, fmt.Errorf("broker connection %q is not defined under brokers: in the env file", name)
	}
	v, err := expand(raw)
	if err != nil {
		return nil, fmt.Errorf("brokers.%s: %w", name, err)
	}
	var out []string
	for _, a := range strings.Split(v, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("brokers.%s is empty", name)
	}
	return out, nil
}
