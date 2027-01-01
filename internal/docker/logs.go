package docker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
)

// previousInstances is how many replaced instances stay available to read.
const previousInstances = 5

// Instance is one task of a service, current or replaced.
type Instance struct {
	ID    string    `json:"id"`
	Slot  int       `json:"slot"`
	State string    `json:"state"`
	Live  bool      `json:"live"`
	Time  time.Time `json:"time"`
}

// ServiceOutput is the recent output of some of a service's instances.
type ServiceOutput struct {
	Logs      string     `json:"logs"`
	Instances []Instance `json:"instances"`
	// Stopped says the live instances have printed nothing, so Logs holds the
	// output of the last replaced one.
	Stopped bool `json:"stopped"`
}

// Logs returns the last lines printed by one instance, or by all live ones when
// instance is empty or no longer exists. A replaced instance that is still
// shutting down is not live, so its messages do not bury those of its successor.
func (d *Docker) Logs(ctx context.Context, service, instance string, lines int) (*ServiceOutput, error) {
	svc, err := d.Service(ctx, service)
	if err != nil {
		return nil, err
	}
	if svc == nil {
		return nil, errors.New("service does not exist")
	}
	tasks, err := d.API.TaskList(ctx, client.TaskListOptions{Filters: client.Filters{}.Add("service", svc.ID)})
	if err != nil {
		return nil, err
	}
	out := &ServiceOutput{Instances: instancesOf(tasks.Items)}

	var chosen, live, previous []Instance
	for _, i := range out.Instances {
		if i.ID == instance {
			chosen = []Instance{i}
		}
		if i.Live {
			live = append(live, i)
		} else {
			previous = append(previous, i)
		}
	}
	if chosen != nil {
		out.Logs, err = d.taskLogs(ctx, chosen, lines)
		return out, err
	}
	if out.Logs, err = d.taskLogs(ctx, live, lines); err != nil || out.Logs != "" {
		return out, err
	}
	// A crash loop leaves the newest live instance without output: show why.
	slices.SortStableFunc(previous, func(a, b Instance) int { return b.Time.Compare(a.Time) })
	for _, p := range previous {
		// An instance that never started, or whose node is gone, has no logs.
		if logs, err := d.taskLogs(ctx, []Instance{p}, lines); err == nil && logs != "" {
			out.Logs, out.Stopped = logs, true
			break
		}
	}
	return out, nil
}

// live reports whether a task is meant to be running: one that waits to be
// restarted counts, one that was replaced does not.
func live(t swarm.Task) bool {
	return t.DesiredState == swarm.TaskStateRunning || t.DesiredState == swarm.TaskStateReady
}

// instancesOf lists live tasks by slot, followed by the latest replaced ones.
func instancesOf(tasks []swarm.Task) []Instance {
	all := []Instance{}
	for _, t := range tasks {
		all = append(all, Instance{t.ID, t.Slot, string(t.Status.State), live(t), t.Status.Timestamp})
	}
	slices.SortFunc(all, func(a, b Instance) int {
		if a.Live != b.Live {
			if a.Live {
				return -1
			}
			return 1
		}
		if a.Live {
			return cmp.Compare(a.Slot, b.Slot)
		}
		return b.Time.Compare(a.Time)
	})
	live := 0
	for live < len(all) && all[live].Live {
		live++
	}
	return all[:min(len(all), live+previousInstances)]
}

// taskLogs merges the output of instances in time order. With more than one,
// each line names its instance.
func (d *Docker) taskLogs(ctx context.Context, instances []Instance, lines int) (string, error) {
	outputs := make([]string, len(instances))
	errs := make([]error, len(instances))
	var wg sync.WaitGroup
	for n, i := range instances {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := d.API.TaskLogs(ctx, i.ID, client.TaskLogsOptions{
				ShowStdout: true, ShowStderr: true, Timestamps: true, Tail: fmt.Sprint(lines),
			})
			if err != nil {
				errs[n] = err
				return
			}
			defer r.Close()
			outputs[n], errs[n] = demux(r)
		}()
	}
	wg.Wait()
	var all strings.Builder
	for n, out := range outputs {
		if len(instances) > 1 {
			out = label(out, instances[n].Slot)
		}
		all.WriteString(out)
		if out != "" && !strings.HasSuffix(out, "\n") {
			all.WriteString("\n")
		}
	}
	// One unreachable instance does not hide the others.
	if all.Len() == 0 {
		return "", errors.Join(errs...)
	}
	return newest(all.String(), lines), nil
}

// label puts the instance number after each line's timestamp.
func label(logs string, slot int) string {
	var out strings.Builder
	for line := range strings.Lines(logs) {
		stamp, text, ok := strings.Cut(line, " ")
		if !ok {
			out.WriteString(line)
			continue
		}
		fmt.Fprintf(&out, "%s [%d] %s", stamp, slot, text)
	}
	return out.String()
}
