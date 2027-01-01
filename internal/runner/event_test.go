package runner

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ruth-tirusew/sleuth/internal/flow"
	"github.com/ruth-tirusew/sleuth/internal/report"
)

func loadEventFlow(t *testing.T, nodes string) (*flow.Flow, error) {
	t.Helper()
	p := t.TempDir() + "/f.yaml"
	if err := os.WriteFile(p, []byte("version: 1\nname: t\nnodes:\n"+nodes), 0o644); err != nil {
		t.Fatal(err)
	}
	return flow.Load(p)
}

func runEvent(t *testing.T, brokers, nodes string, opts Options) *report.Run {
	t.Helper()
	f, err := loadEventFlow(t, nodes)
	if err != nil {
		t.Fatal(err)
	}
	r, _, err := Run(f, &EnvConfig{Brokers: map[string]string{"k": brokers}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestEventValidation(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"no connection":   {`{topic: t, match: {key: a}}`, "event.connection"},
		"no topic":        {`{connection: k, match: {key: a}}`, "event.topic"},
		"templated topic": {`{connection: k, topic: "{{ .env.t }}", match: {key: a}}`, "plain name"},
		"no match":        {`{connection: k, topic: t}`, "event.match"},
		"bad timeout":     {`{connection: k, topic: t, match: {key: a}, timeout: soon}`, "event.timeout"},
		"unknown field":   {`{connection: k, topik: t, match: {key: a}}`, `did you mean "topic"`},
	} {
		if _, err := loadEventFlow(t, "  - id: e\n    event: "+c.body+"\n"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want error containing %q, got %v", name, c.want, err)
		}
	}
	cleanup := "  - {id: a, transform: {set: {x: 1}}}\nfinally:\n  - {id: e, event: {connection: k, topic: t, match: {key: a}}}\n"
	if _, err := loadEventFlow(t, cleanup); err == nil || !strings.Contains(err.Error(), "cannot clean up") {
		t.Errorf("event in finally: got %v", err)
	}
}

func TestEventConnectionFailures(t *testing.T) {
	const node = "  - id: e\n    event: {connection: %s, topic: t, match: {key: a}, timeout: 1s}\n"
	// Options.Timeout is not set: an unreachable broker must fail by itself
	if s := runEvent(t, "127.0.0.1:1", fmt.Sprintf(node, "k"), Options{}).Steps[0]; s.ErrorKind != KindInfra {
		t.Errorf("unreachable broker: got %s: %s", s.ErrorKind, s.Error)
	}
	if s := runEvent(t, "127.0.0.1:1", fmt.Sprintf(node, "other"), Options{}).Steps[0]; s.ErrorKind != KindSpec {
		t.Errorf("undefined connection: got %s: %s", s.ErrorKind, s.Error)
	}
}

// Against a real Kafka; the test creates and deletes its own topics:
// SLEUTH_TEST_KAFKA_BROKERS=127.0.0.1:9092 go test ./internal/runner -run LiveKafka
func TestLiveKafkaEvents(t *testing.T) {
	brokers := os.Getenv("SLEUTH_TEST_KAFKA_BROKERS")
	if brokers == "" {
		t.Skip("SLEUTH_TEST_KAFKA_BROKERS not set")
	}
	bg, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cl, err := kgo.NewClient(kgo.SeedBrokers(strings.Split(brokers, ",")...))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	admin := kadm.NewClient(cl)

	const first = "  - {id: first, transform: {set: {ref: R1}}}\n"
	const wait = first + "  - id: e\n    event: {connection: k, topic: %s, match: {value.ref: \"{{ .nodes.first.out.ref }}\"}, timeout: %s, extract: {id: value.id}}\n"
	const paid = `{"ref":"R1","id":9007199254740993,"amount":100}`

	for _, c := range []struct {
		name, nodes    string
		noTopic        bool
		before, during []string
		timeout, kind  string
		seen           int
	}{
		{name: "published before the event node starts", nodes: wait, timeout: "10s",
			during: []string{`not json`, `{"ref":"R2"}`, paid}, seen: 3},
		{name: "topic created during the run", nodes: wait, timeout: "20s", noTopic: true, during: []string{paid}, seen: 1},
		{name: "an event from before the run does not count", nodes: wait, timeout: "1s", before: []string{paid}, kind: KindTimeout},
		{name: "a wrong value fails the assertion", timeout: "10s", during: []string{paid}, seen: 1, kind: KindAssertion,
			nodes: wait + "    assert: [{path: nodes.e.event.value.amount, equals: 250}]\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			topic := "sleuth-test-" + NewRunUID()
			create := func() {
				if _, err := admin.CreateTopic(bg, 1, 1, nil, topic); err != nil {
					t.Fatal(err)
				}
			}
			publish := func(values []string) {
				for _, v := range values {
					if err := cl.ProduceSync(bg, &kgo.Record{Topic: topic, Value: []byte(v)}).FirstErr(); err != nil {
						t.Fatal(err)
					}
				}
			}
			if !c.noTopic {
				create()
			}
			defer admin.DeleteTopics(bg, topic)
			publish(c.before)
			// OnEvent runs on this goroutine before the next node starts, so the events are
			// already in the topic when the event node begins to read
			opts := Options{OnEvent: func(e Event) {
				if e.Type == "step_done" && e.ID == "first" {
					if c.noTopic {
						create()
					}
					publish(c.during)
				}
			}}
			s := runEvent(t, brokers, fmt.Sprintf(c.nodes, topic, c.timeout), opts).Steps[1]
			if s.ErrorKind != c.kind || s.Event.Seen != c.seen {
				t.Fatalf("got kind %q, %d seen (%s); want kind %q, %d seen", s.ErrorKind, s.Event.Seen, s.Error, c.kind, c.seen)
			}
			if c.kind == "" && fmt.Sprint(s.Output["id"]) != "9007199254740993" {
				t.Errorf("extracted id = %v, want it exact", s.Output["id"])
			}
		})
	}
	groups, err := admin.ListGroups(bg)
	if err != nil || len(groups) != 0 {
		t.Errorf("reading must not create consumer groups: %v %v", groups, err)
	}
}
