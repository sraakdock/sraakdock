package core

import (
	"bufio"
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
	"github.com/sraakdock/sraakdock/internal/config"
)

// agentScript prints one server's counters every few seconds. It runs on every
// node; the manager reads the lines through Docker's service logs, so no port
// is opened. CPU and memory in /proc are the host's, the host's network
// counters are those of its first process, and / lives on Docker's data disk.
const agentScript = `while :; do
  read -r _ u n s i w q sq st _ < /host/proc/stat
  cores=$(grep -c '^cpu[0-9]' /host/proc/stat)
  mem=$(awk '/^MemTotal:/{t=$2} /^MemAvailable:/{a=$2} END{printf "%.0f %.0f", t, a}' /host/proc/meminfo)
  disk=$(df -Pk / | awk 'END{printf "%.0f %.0f", $2, $4}')
  net=$(awk 'NR>2{sub(":"," "); if ($1 !~ /^(lo|docker|br-|veth|virbr)/) {r+=$2; t+=$10}} END{printf "%.0f %.0f", r, t}' /host/proc/1/net/dev)
  echo "sdm1 $NODE_ID $((u+n+s+i+w+q+sq+st)) $((i+w)) $cores $mem $disk $net"
  sleep 2
done`

const (
	sampleEvery = 2 * time.Second
	// maxSamples keeps about three minutes of history.
	maxSamples = 90
	staleAfter = 10 * time.Second
)

// Sample is one reading; byte counts are bytes and rates are bytes a second.
type Sample struct {
	Time      int64   `json:"time"`
	CPU       float64 `json:"cpu"`
	Cores     int     `json:"cores"`
	MemUsed   int64   `json:"memUsed"`
	MemTotal  int64   `json:"memTotal"`
	DiskUsed  int64   `json:"diskUsed"`
	DiskTotal int64   `json:"diskTotal"`
	Rx        float64 `json:"rx"`
	Tx        float64 `json:"tx"`
}

type counters struct {
	at                     time.Time
	cpu, idle              float64
	rx, tx                 float64
	cores                  int
	memTotal, memAvailable int64
	diskTotal, diskFree    int64
}

func parseCounters(line string, at time.Time) (node string, c counters, ok bool) {
	f := strings.Fields(line)
	if len(f) != 11 || f[0] != "sdm1" {
		return "", c, false
	}
	var n [9]float64
	for i := range n {
		v, err := strconv.ParseFloat(f[i+2], 64)
		if err != nil {
			return "", c, false
		}
		n[i] = v
	}
	return f[1], counters{
		at: at, cpu: n[0], idle: n[1], cores: int(n[2]),
		memTotal: int64(n[3]) * 1024, memAvailable: int64(n[4]) * 1024,
		diskTotal: int64(n[5]) * 1024, diskFree: int64(n[6]) * 1024,
		rx: n[7], tx: n[8],
	}, true
}

// sampleBetween turns two readings of the running counters into rates.
func sampleBetween(prev, cur counters) Sample {
	s := Sample{
		Time: cur.at.UnixMilli(), Cores: cur.cores,
		MemTotal: cur.memTotal, MemUsed: cur.memTotal - cur.memAvailable,
		DiskTotal: cur.diskTotal, DiskUsed: cur.diskTotal - cur.diskFree,
	}
	if total := cur.cpu - prev.cpu; total > 0 {
		s.CPU = min(max(100*(1-(cur.idle-prev.idle)/total), 0), 100)
	}
	if secs := cur.at.Sub(prev.at).Seconds(); secs > 0 {
		s.Rx = max(cur.rx-prev.rx, 0) / secs
		s.Tx = max(cur.tx-prev.tx, 0) / secs
	}
	return s
}

type monitor struct {
	mu      sync.Mutex
	last    map[string]counters
	history map[string][]Sample
}

func (m *monitor) add(line string, at time.Time) {
	node, cur, ok := parseCounters(line, at)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.last == nil {
		m.last, m.history = map[string]counters{}, map[string][]Sample{}
	}
	prev, seen := m.last[node]
	// Lines that arrive in a burst give no meaningful rate.
	if seen && cur.at.Sub(prev.at) < sampleEvery/2 {
		return
	}
	m.last[node] = cur
	if !seen || cur.at.Sub(prev.at) > staleAfter {
		return
	}
	h := append(m.history[node], sampleBetween(prev, cur))
	m.history[node] = h[max(len(h)-maxSamples, 0):]
}

// samples copies the recent history of the given nodes.
func (m *monitor) samples(nodes []string) map[string][]Sample {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]Sample{}
	for _, n := range nodes {
		out[n] = slices.Clone(m.history[n])
	}
	return out
}

func online(h []Sample, now time.Time) bool {
	return len(h) > 0 && now.Sub(time.UnixMilli(h[len(h)-1].Time)) < staleAfter
}

// combine adds up the online nodes, one point per interval. CPU is weighted by
// cores. Points before every node had reported are left out, so that the sum
// does not appear to jump.
func combine(history map[string][]Sample, now time.Time) []Sample {
	var live [][]Sample
	for _, h := range history {
		if online(h, now) {
			live = append(live, h)
		}
	}
	out := []Sample{}
	if len(live) == 0 {
		return out
	}
	step := sampleEvery.Milliseconds()
	for t := now.UnixMilli() - (maxSamples-1)*step; t <= now.UnixMilli(); t += step {
		sum, n := Sample{Time: t}, 0
		for _, h := range live {
			// The latest reading at or just before this point.
			i, found := slices.BinarySearchFunc(h, t, func(s Sample, t int64) int { return int(s.Time - t) })
			if !found {
				i--
			}
			if i < 0 || t-h[i].Time > 3*step {
				break
			}
			s := h[i]
			sum.CPU += s.CPU * float64(s.Cores)
			sum.Cores += s.Cores
			sum.MemUsed += s.MemUsed
			sum.MemTotal += s.MemTotal
			sum.DiskUsed += s.DiskUsed
			sum.DiskTotal += s.DiskTotal
			sum.Rx += s.Rx
			sum.Tx += s.Tx
			n++
		}
		if n == len(live) && sum.Cores > 0 {
			sum.CPU /= float64(sum.Cores)
			out = append(out, sum)
		}
	}
	return out
}

type NodeMetrics struct {
	ID       string  `json:"id"`
	Hostname string  `json:"hostname"`
	Role     string  `json:"role"`
	Online   bool    `json:"online"`
	Latest   *Sample `json:"latest"`
}

type Metrics struct {
	Nodes []NodeMetrics `json:"nodes"`
	// Series is the history of the chosen node, or of all nodes combined.
	Series []Sample `json:"series"`
}

// Metrics reports resource use: of one node, or of the cluster if node is empty.
func (c *Core) Metrics(ctx context.Context, node string) (*Metrics, error) {
	nodes, err := c.Nodes(ctx)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, n := range nodes {
		ids = append(ids, n.ID)
	}
	if node != "" && !slices.Contains(ids, node) {
		return nil, NotFound("node does not exist")
	}
	now := time.Now()
	history := c.monitor.samples(ids)
	m := &Metrics{Nodes: []NodeMetrics{}}
	for _, n := range nodes {
		nm := NodeMetrics{ID: n.ID, Hostname: n.Hostname, Role: n.Role, Online: online(history[n.ID], now)}
		if h := history[n.ID]; nm.Online {
			nm.Latest = &h[len(h)-1]
		}
		m.Nodes = append(m.Nodes, nm)
	}
	if node == "" {
		m.Series = combine(history, now)
	} else if m.Series = history[node]; m.Series == nil {
		m.Series = []Sample{}
	}
	return m, nil
}

// ensureAgent runs the collector on every node, including ones added later.
func (c *Core) ensureAgent(ctx context.Context) error {
	cur, err := c.Docker.Service(ctx, config.AgentService)
	if err != nil {
		return err
	}
	if cur != nil {
		cs := cur.Spec.TaskTemplate.ContainerSpec
		if trimDigest(cs.Image) == c.Cfg.AgentImage && len(cs.Command) == 3 && cs.Command[2] == agentScript {
			return nil
		}
	}
	memory := int64(32 << 20)
	return c.Docker.Apply(ctx, swarm.ServiceSpec{
		Annotations: swarm.Annotations{Name: config.AgentService},
		Mode:        swarm.ServiceMode{Global: &swarm.GlobalService{}},
		TaskTemplate: swarm.TaskSpec{
			ContainerSpec: &swarm.ContainerSpec{
				Image:   c.Cfg.AgentImage,
				Command: []string{"/bin/sh", "-c", agentScript},
				Env:     []string{"NODE_ID={{.Node.ID}}"},
				Mounts:  []mount.Mount{bind("/proc", "/host/proc", true)},
			},
			Resources: &swarm.ResourceRequirements{Limits: &swarm.Limit{MemoryBytes: memory}},
			LogDriver: &swarm.Driver{Name: "json-file", Options: map[string]string{"max-size": "1m", "max-file": "1"}},
		},
	}, "")
}

// collectMetrics follows the collectors' output for as long as ctx lives.
func (c *Core) collectMetrics(ctx context.Context) {
	for ctx.Err() == nil {
		if err := c.followAgent(ctx); err != nil && ctx.Err() == nil {
			c.Log.Warn("reading server metrics", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
}

func (c *Core) followAgent(ctx context.Context) error {
	svc, err := c.Docker.Service(ctx, config.AgentService)
	if err != nil || svc == nil {
		return err
	}
	// Reconnect now and then, which also picks up servers that joined since.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	logs, err := c.Docker.API.ServiceLogs(ctx, svc.ID, client.ServiceLogsOptions{ShowStdout: true, Follow: true, Tail: "0"})
	if err != nil {
		return err
	}
	defer logs.Close()
	r, w := io.Pipe()
	go func() {
		_, err := stdcopy.StdCopy(w, io.Discard, logs)
		w.CloseWithError(err)
	}()
	defer r.Close()
	lines := bufio.NewScanner(r)
	for lines.Scan() {
		c.monitor.add(lines.Text(), time.Now())
	}
	if ctx.Err() != nil {
		return nil
	}
	return lines.Err()
}
