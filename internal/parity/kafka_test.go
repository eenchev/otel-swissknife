package parity

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

// kafkaEnv makes all clusters of the tests use a Kafka log: "fake", or the
// addresses of real brokers with a comma between them.
const kafkaEnv = "OSK_KAFKA_LOG"

// kafkaLog returns the kafka_log section of a cluster with its own topic, or
// nothing when the tests do not ask for a Kafka log.
func kafkaLog(t *testing.T, partitions int) string {
	t.Helper()
	switch env := os.Getenv(kafkaEnv); env {
	case "":
		return ""
	case "fake":
		return kafkaSection(t, fakeBrokers(t).ListenAddrs(), partitions)
	default:
		return kafkaSection(t, strings.Split(env, ","), partitions)
	}
}

func fakeBrokers(t *testing.T) *kfake.Cluster {
	t.Helper()
	c, err := kfake.NewCluster(kfake.NumBrokers(1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// kafkaSection makes a topic on the brokers and returns the config for it.
func kafkaSection(t *testing.T, brokers []string, partitions int) string {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	topic := fmt.Sprintf("events-%d", time.Now().UnixNano())
	replicas := min(len(brokers), 3)
	insync := strconv.Itoa((replicas + 1) / 2)
	if _, err := kadm.NewClient(cl).CreateTopic(t.Context(), int32(partitions), int16(replicas),
		map[string]*string{"min.insync.replicas": &insync}, topic); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("kafka_log: {brokers: [%s], topic: %s}\n", strings.Join(brokers, ", "), topic)
}

// The Kafka log with failures while clients send: an analyzer is killed, one
// hangs longer than its leases, the brokers are away for a time, and an
// ingestor is killed.
func TestFleetKafkaLog(t *testing.T) {
	multi(t)
	f := newFleet(t, 6)
	brokers := fakeBrokers(t)
	var down atomic.Bool
	brokers.Control(func(kmsg.Request) (kmsg.Response, error, bool) {
		brokers.KeepControl()
		return nil, errors.New("down"), down.Load()
	})
	f.kafka = kafkaSection(t, brokers.ListenAddrs(), 6)
	f.main("main", false)
	f.ingestor("ing-1", "")
	f.ingestor("ing-2", "")
	for _, id := range []string{"an-1", "an-2", "an-3"} {
		f.analyzer(id)
	}
	f.sharedBy("an-1", "an-2", "an-3")
	stop := f.clients(40, 20*time.Millisecond, "ing-1", "ing-2")
	defer stop()
	stopReads := f.readAll()
	defer stopReads()

	f.kill("an-1")
	f.sharedBy("an-2", "an-3")
	f.signal("an-2", syscall.SIGSTOP)
	f.sharedBy("an-3")
	f.signal("an-2", syscall.SIGCONT)
	down.Store(true)
	time.Sleep(5 * time.Second)
	down.Store(false)
	f.start(f.nodes["an-1"])
	f.kill("ing-1")
	time.Sleep(time.Second)
	f.start(f.nodes["ing-1"])
	f.sharedBy("an-1", "an-2", "an-3")
	before, _ := f.ledger.copy()
	f.wait("the clients to go on", func() bool { now, _ := f.ledger.copy(); return len(now) > len(before)+500 })
	f.wait("an archive segment", func() bool { return f.metric("an-3", "analyzer_archived_segments_total") > 0 })
	stop()
	stopReads()
	f.settle("ing-1")
}
