package core

// Port suggestions come from what the app's deployed build exposes.

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
)

// dockerfilePorts returns the TCP ports the final stage of a Dockerfile
// exposes. It returns nothing if they cannot be told from the text alone.
func dockerfilePorts(path string) []int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	text := strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\\\n", " ")
	stages := map[string][]int{}
	var ports []int
	stage, unknown := "", false
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || strings.HasPrefix(f[0], "#") {
			continue
		}
		switch strings.ToUpper(f[0]) {
		case "FROM":
			if stage != "" {
				stages[stage] = ports
			}
			args := f[1:]
			for len(args) > 1 && strings.HasPrefix(args[0], "--") {
				args = args[1:]
			}
			// A stage built on an earlier one keeps its ports.
			ports, stage, unknown = slices.Clone(stages[strings.ToLower(args[0])]), "", false
			if len(args) == 3 && strings.EqualFold(args[1], "as") {
				stage = strings.ToLower(args[2])
			}
		case "EXPOSE":
			for _, p := range f[1:] {
				if strings.HasPrefix(p, "#") {
					break
				}
				if strings.Contains(p, "$") {
					unknown = true
				}
				ports = appendPort(ports, p)
			}
		}
	}
	if unknown {
		return nil
	}
	slices.Sort(ports)
	return ports
}

// appendPort adds a "80" or "80/tcp" value once; anything else is ignored.
func appendPort(ports []int, value string) []int {
	number, protocol, _ := strings.Cut(value, "/")
	n, err := strconv.Atoi(number)
	if err != nil || n < 1 || n > 65535 || (protocol != "" && !strings.EqualFold(protocol, "tcp")) || slices.Contains(ports, n) {
		return ports
	}
	return append(ports, n)
}

// ExposedPorts lists the ports of the app's deployed version: those of its
// Dockerfile, otherwise those of the image.
func (c *Core) ExposedPorts(ctx context.Context, name string) ([]int, error) {
	a, err := c.App(name)
	if err != nil {
		return nil, err
	}
	none := []int{}
	if a.DeployedVersion == 0 {
		return none, nil
	}
	b, err := c.Store.BuildByVersion(name, a.DeployedVersion)
	if err != nil {
		return none, nil
	}
	if len(b.Ports) > 0 {
		return b.Ports, nil
	}
	// An image deploy, or a build from before ports were recorded.
	out, err := c.Docker.Output(ctx, "image", "inspect", "--format", "{{json .Config.ExposedPorts}}", b.Image)
	if err != nil {
		return none, nil // the image may no longer be on this server
	}
	var exposed map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(out)), &exposed) != nil {
		return none, nil
	}
	ports := none
	for p := range exposed {
		ports = appendPort(ports, p)
	}
	slices.Sort(ports)
	return ports, nil
}
