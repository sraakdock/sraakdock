package core

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
	"golang.org/x/crypto/ssh"

	"github.com/sraakdock/sraakdock/internal/model"
)

type Node struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
	Role     string `json:"role"`
	Address  string `json:"address"`
	State    string `json:"state"`
	Leader   bool   `json:"leader"`
	Current  bool   `json:"current"`
	CPUs     int64  `json:"cpus"`
	Memory   int64  `json:"memory"`
	Engine   string `json:"engine"`
}

func (c *Core) Nodes(ctx context.Context) ([]Node, error) {
	res, err := c.Docker.API.NodeList(ctx, client.NodeListOptions{})
	if err != nil {
		return nil, err
	}
	out := []Node{}
	for _, n := range res.Items {
		node := Node{
			ID: n.ID, Hostname: n.Description.Hostname, Role: string(n.Spec.Role), Address: n.Status.Addr,
			State: string(n.Status.State), Current: n.ID == c.NodeID,
			CPUs: n.Description.Resources.NanoCPUs / 1e9, Memory: n.Description.Resources.MemoryBytes,
			Engine: n.Description.Engine.EngineVersion,
		}
		if n.ManagerStatus != nil {
			node.Leader = n.ManagerStatus.Leader
			host, _, err := net.SplitHostPort(n.ManagerStatus.Addr)
			if err == nil {
				node.Address = host
			}
		}
		out = append(out, node)
	}
	return out, nil
}

type NewNode struct {
	Host       string `json:"host"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	PrivateKey string `json:"privateKey"`
	Role       string `json:"role"`
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9.:-]+$`)

// nodeSigner returns this installation's own SSH key, creating it on first use.
func (c *Core) nodeSigner() (ssh.Signer, error) {
	var sealed string
	err := c.Store.UpdateSettings(func(s *model.Settings) error {
		if s.NodeKeyEnc == "" {
			_, priv, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				return err
			}
			block, err := ssh.MarshalPrivateKey(priv, "sraakdock")
			if err != nil {
				return err
			}
			s.NodeKeyEnc = c.Box.Seal(string(pem.EncodeToMemory(block)))
		}
		sealed = s.NodeKeyEnc
		return nil
	})
	if err != nil {
		return nil, err
	}
	key, err := c.Box.Open(sealed)
	if err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey([]byte(key))
}

// NodePublicKey is the authorized_keys line to add on a server before joining it.
func (c *Core) NodePublicKey() (string, error) {
	signer, err := c.nodeSigner()
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	return line + " sraakdock", nil
}

// AddNode joins a server that has Docker installed to the swarm over SSH.
// A private key given here is used once and not stored; without one, the
// installation's own key is used.
func (c *Core) AddNode(ctx context.Context, n NewNode) error {
	if !hostRe.MatchString(n.Host) {
		return Invalid("invalid host")
	}
	if n.Role != "worker" && n.Role != "manager" {
		return Invalid("role must be worker or manager")
	}
	if n.Port == 0 {
		n.Port = 22
	}
	if n.User == "" {
		n.User = "root"
	}
	s, err := c.settings()
	if err != nil {
		return err
	}
	if s.DefaultRegistry == "" {
		return Invalid("choose a default push registry first, so other servers can pull your images")
	}
	var signer ssh.Signer
	if key := strings.TrimSpace(strings.ReplaceAll(n.PrivateKey, "\r\n", "\n")); key == "" {
		if signer, err = c.nodeSigner(); err != nil {
			return err
		}
	} else if signer, err = ssh.ParsePrivateKey([]byte(key + "\n")); err != nil {
		return Invalid("cannot read the private key (it must be an OpenSSH key without a passphrase): %v", err)
	}
	info, err := c.Docker.API.SwarmInspect(ctx, client.SwarmInspectOptions{})
	if err != nil {
		return err
	}
	self, err := c.Docker.API.Info(ctx, client.InfoOptions{})
	if err != nil {
		return err
	}
	token := info.Swarm.JoinTokens.Worker
	if n.Role == "manager" {
		token = info.Swarm.JoinTokens.Manager
	}

	addr := net.JoinHostPort(n.Host, strconv.Itoa(n.Port))
	conn, err := (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return Invalid("cannot connect to %s: %v", addr, err)
	}
	conn.SetDeadline(time.Now().Add(3 * time.Minute))
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User: n.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		// First contact with a server the admin just named; there is no known key to compare.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		conn.Close()
		return Invalid("SSH login failed: %v", err)
	}
	cl := ssh.NewClient(sshConn, chans, reqs)
	defer cl.Close()
	run := func(cmd string) (string, error) {
		sess, err := cl.NewSession()
		if err != nil {
			return "", err
		}
		defer sess.Close()
		var out bytes.Buffer
		sess.Stdout, sess.Stderr = &out, &out
		if n.User != "root" {
			cmd = "sudo -n " + cmd
		}
		err = sess.Run(cmd)
		return strings.TrimSpace(out.String()), err
	}
	state, err := run("docker info --format '{{.Swarm.LocalNodeState}}'")
	if err != nil {
		return Invalid("Docker is not usable on %s: %s", n.Host, state)
	}
	if state != "inactive" {
		return Conflict("%s is already part of a swarm (%s)", n.Host, state)
	}
	// The join token goes over the encrypted session and is not logged.
	out, err := run(fmt.Sprintf("docker swarm join --advertise-addr %s --token %s %s:2377",
		shellQuote(n.Host), token, shellQuote(self.Info.Swarm.NodeAddr)))
	if err != nil {
		return Invalid("joining failed: %s", out)
	}
	return nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// RemoveNode drains a node and removes it from the swarm.
func (c *Core) RemoveNode(ctx context.Context, id string) error {
	if id == c.NodeID {
		return Invalid("this server cannot be removed")
	}
	apps, err := c.Store.Apps()
	if err != nil {
		return err
	}
	for _, a := range apps {
		if a.NodeID == id {
			return Conflict("app %s is pinned to this node; move it first", a.Name)
		}
	}
	databases, err := c.Store.DatabaseServers()
	if err != nil {
		return err
	}
	for _, d := range databases {
		if d.NodeID == id || (d.Replica != nil && d.Replica.NodeID == id) {
			return Conflict("database server %s runs on this node; delete it or its replica first", d.Name)
		}
	}
	res, err := c.Docker.API.NodeList(ctx, client.NodeListOptions{})
	if err != nil {
		return err
	}
	i := slices.IndexFunc(res.Items, func(n swarm.Node) bool { return n.ID == id })
	if i < 0 {
		return NotFound("node does not exist")
	}
	n := res.Items[i]
	if n.Spec.Role == swarm.NodeRoleManager {
		return Invalid("demote the manager with `docker node demote` before removing it")
	}
	n.Spec.Availability = swarm.NodeAvailabilityDrain
	if _, err := c.Docker.API.NodeUpdate(ctx, id, client.NodeUpdateOptions{Version: n.Version, Spec: n.Spec}); err != nil {
		return err
	}
	_, err = c.Docker.API.NodeRemove(ctx, id, client.NodeRemoveOptions{Force: true})
	return err
}
