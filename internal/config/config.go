// Package config holds paths, Docker resource names and overridable settings.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

var Version = "0.1.0"

// The commit this binary was built from, set by the image build.
var Commit, CommitDate string

const (
	NetworkName     = "sraakdock-net"
	ControlService  = "sraakdock"
	NginxService    = "sraakdock-nginx"
	CertbotService  = "sraakdock-certbot"
	RegistryService = "sraakdock-registry"
	KeySecretName   = "sraakdock-key"
	AgentService    = "sraakdock-agent"
	AppPrefix       = "sd-"
	VolumePrefix    = "sd--"
	ControlPort     = 3000
	LabelApp        = "sraakdock.app"
	GitShaEnv       = "SRAAKDOCK_GIT_COMMIT_SHA"
)

// Config can be partly overridden by <base>/data/config-override.json.
// The base directory must be the same path on the host and in the container,
// because it is used as the source of bind mounts.
type Config struct {
	BaseDir       string `json:"-"`
	NginxImage    string `json:"nginxImage"`
	CertbotImage  string `json:"certbotImage"`
	RegistryImage string `json:"registryImage"`
	AgentImage    string `json:"agentImage"`
	HTTPPort      int    `json:"httpPort"`
	HTTPSPort     int    `json:"httpsPort"`
	BuildHistory  int    `json:"buildHistory"`
	LogLines      int    `json:"logLines"`
	// Where the update check looks for the published image.
	UpdateRegistry   string `json:"updateRegistry"`
	UpdateRepository string `json:"updateRepository"`
}

func Load(base string) (*Config, error) {
	c := &Config{
		BaseDir:       base,
		NginxImage:    "nginx:1.29-alpine",
		CertbotImage:  "certbot/certbot:latest",
		RegistryImage: "registry:3",
		AgentImage:    "alpine:3.22",
		HTTPPort:      80,
		HTTPSPort:     443,
		BuildHistory:  50,
		LogLines:      500,

		UpdateRegistry:   "ghcr.io",
		UpdateRepository: "sraakdock/sraakdock",
	}
	b, err := os.ReadFile(c.Data("config-override.json"))
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	return c, json.Unmarshal(b, c)
}

func (c *Config) Data(p ...string) string {
	return filepath.Join(append([]string{c.BaseDir, "data"}, p...)...)
}

func (c *Config) Temp(p ...string) string {
	return filepath.Join(append([]string{c.BaseDir, "temp"}, p...)...)
}
