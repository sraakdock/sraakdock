package docker

import (
	"testing"
	"time"

	"github.com/moby/moby/api/types/swarm"
)

func TestNewestOrdersLogsByTime(t *testing.T) {
	// As Docker returns them: one container after another.
	in := "2026-01-01T10:00:02.000000000Z old stops\n2026-01-01T09:00:00.000000000Z older\n" +
		"2026-01-01T10:00:01.000000000Z new starts\n2026-01-01T10:00:03.000000000Z new serves\n"
	want := "2026-01-01T10:00:01.000000000Z new starts\n2026-01-01T10:00:02.000000000Z old stops\n2026-01-01T10:00:03.000000000Z new serves\n"
	if got := newest(in, 3); got != want {
		t.Fatalf("got %q", got)
	}
	if newest("", 3) != "" {
		t.Fatal("no logs")
	}
}

func TestInstancesOf(t *testing.T) {
	at := time.Now()
	task := func(id string, slot int, desired swarm.TaskState, age int) swarm.Task {
		return swarm.Task{ID: id, Slot: slot, DesiredState: desired, Status: swarm.TaskStatus{Timestamp: at.Add(-time.Duration(age) * time.Minute)}}
	}
	tasks := []swarm.Task{task("old", 1, swarm.TaskStateShutdown, 0), task("b", 2, swarm.TaskStateRunning, 1), task("a", 1, swarm.TaskStateRunning, 2)}
	for n := range 6 {
		tasks = append(tasks, task("gone", 1, swarm.TaskStateShutdown, 10+n))
	}
	got := instancesOf(tasks)
	if len(got) != 2+previousInstances || got[0].ID != "a" || got[1].ID != "b" || got[2].ID != "old" || got[2].Live {
		t.Fatalf("unexpected order: %+v", got)
	}
}

func TestLabel(t *testing.T) {
	if got := label("t1 hello world\nt2 bye\n", 3); got != "t1 [3] hello world\nt2 [3] bye\n" {
		t.Fatalf("got %q", got)
	}
}
