// Package model holds the persisted types.
package model

import "time"

// KeyValue is an environment variable. The value of a secret is stored
// encrypted and is never sent to clients.
type KeyValue struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Secret bool   `json:"secret,omitempty"`
	// Unset marks a secret without a value in responses; it is not stored.
	Unset bool `json:"unset,omitempty"`
}

type Volume struct {
	ContainerPath string `json:"containerPath"`
	VolumeName    string `json:"volumeName,omitempty"`
	HostPath      string `json:"hostPath,omitempty"`
	ReadOnly      bool   `json:"readOnly,omitempty"`
}

type Port struct {
	ContainerPort uint32 `json:"containerPort"`
	HostPort      uint32 `json:"hostPort"`
	Protocol      string `json:"protocol,omitempty"`
	PublishMode   string `json:"publishMode,omitempty"`
}

type Domain struct {
	Domain string `json:"domain"`
	SSL    bool   `json:"ssl"`
	// Dynamic domains come from the list the app serves.
	Dynamic bool `json:"dynamic,omitempty"`
}

// DynamicDomains says where an app lists the domains it wants, and how often to ask.
type DynamicDomains struct {
	Enabled  bool   `json:"enabled"`
	Path     string `json:"path"`
	Interval string `json:"interval"` // such as 60s, 10m, 1h or 1d
}

// CORS lets pages of other origins call an app. nginx answers for the app.
type CORS struct {
	Enabled        bool     `json:"enabled"`
	Origins        []string `json:"origins"` // "*", or such as https://a.com or https://*.a.com
	Methods        []string `json:"methods"`
	Headers        []string `json:"headers"` // allowed request headers; empty allows what is asked
	ExposedHeaders []string `json:"exposedHeaders"`
	Credentials    bool     `json:"credentials"`
	MaxAge         int      `json:"maxAge"` // seconds a browser may remember a preflight
}

type BasicAuth struct {
	User         string `json:"user"`
	PasswordHash string `json:"passwordHash"`
}

type GitRepo struct {
	Repo         string `json:"repo"`
	Branch       string `json:"branch"`
	User         string `json:"user"`
	PasswordEnc  string `json:"passwordEnc"`
	SSHKeyEnc    string `json:"sshKeyEnc"`
	WebhookToken string `json:"webhookToken"`
	// GitHub clones through the connected GitHub app.
	GitHub bool `json:"github,omitempty"`
}

type App struct {
	Name              string         `json:"name"`
	ProjectID         string         `json:"projectId"`
	Description       string         `json:"description"`
	Tags              []string       `json:"tags"`
	InstanceCount     uint64         `json:"instanceCount"`
	NotExposed        bool           `json:"notExposed"`
	ContainerHTTPPort uint32         `json:"containerHttpPort"`
	Websocket         bool           `json:"websocket"`
	NodeID            string         `json:"nodeId"`
	EnvVars           []KeyValue     `json:"envVars"`
	EnvInBuild        bool           `json:"envInBuild"`
	Volumes           []Volume       `json:"volumes"`
	Ports             []Port         `json:"ports"`
	SubdomainSSL      bool           `json:"subdomainSsl"`
	Domains           []Domain       `json:"domains"`
	DynamicDomains    DynamicDomains `json:"dynamicDomains"`
	RedirectDomain    string         `json:"redirectDomain"`
	RedirectCode      int            `json:"redirectCode"`
	BasicAuth         *BasicAuth     `json:"basicAuth,omitempty"`
	CORS              *CORS          `json:"cors"`
	NginxTemplate     string         `json:"nginxTemplate"`
	ServiceOverride   string         `json:"serviceOverride"`
	DeployToken       string         `json:"deployToken"`
	Git               *GitRepo       `json:"git,omitempty"`
	// Command replaces the image's default arguments, as in a compose file.
	Command []string `json:"command,omitempty"`
	// Dockerfile is the file built in a repository; empty for "Dockerfile".
	Dockerfile      string    `json:"dockerfile,omitempty"`
	DeployedVersion int       `json:"deployedVersion"`
	CreatedAt       time.Time `json:"createdAt"`
}

type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ParentID    string `json:"parentId"`
	Description string `json:"description"`
}

const (
	BuildQueued   = "queued"
	BuildRunning  = "building"
	BuildSuccess  = "success"
	BuildFailed   = "failed"
	SourceImage   = "image"
	SourceFile    = "dockerfile"
	SourceArchive = "archive"
	SourceGit     = "git"
)

// Source says what to build. Content holds an image name, a Dockerfile or the
// path of an uploaded archive, depending on Type.
type Source struct {
	Type    string `json:"type"`
	Content string `json:"content,omitempty"`
	GitHash string `json:"gitHash,omitempty"`
}

// Build is one deployment attempt. A successful build is an app version.
type Build struct {
	ID         int64      `json:"id"`
	App        string     `json:"app"`
	Version    int        `json:"version"`
	Status     string     `json:"status"`
	Source     Source     `json:"-"`
	SourceType string     `json:"sourceType"`
	Image      string     `json:"image"`
	GitHash    string     `json:"gitHash"`
	Ports      []int      `json:"-"` // exposed by the Dockerfile
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

type Registry struct {
	ID          string `json:"id"`
	Domain      string `json:"domain"`
	User        string `json:"user"`
	PasswordEnc string `json:"passwordEnc"`
	Prefix      string `json:"prefix"`
	SelfHosted  bool   `json:"selfHosted"`
}

type CertRule struct {
	Domain  string `json:"domain"`
	Command string `json:"command"`
}

type CleanupSchedule struct {
	Enabled  bool   `json:"enabled"`
	Cron     string `json:"cron"`
	KeepLast int    `json:"keepLast"`
}

// Settings is the single global configuration record.
type Settings struct {
	RootDomain      string `json:"rootDomain"`
	DashboardDomain string `json:"dashboardDomain"`
	DashboardSSL    bool   `json:"dashboardSsl"`
	Email           string `json:"email"`
	ACMEStaging     bool   `json:"acmeStaging"`
	PasswordHash    string `json:"passwordHash"`
	// SetupCodeHash guards the first-time setup, until there is a password.
	SetupCodeHash   string          `json:"setupCodeHash,omitempty"`
	OTPSecretEnc    string          `json:"otpSecretEnc"`
	OTPPendingEnc   string          `json:"otpPendingEnc"`
	OTPLastStep     int64           `json:"otpLastStep"`
	InstanceID      string          `json:"instanceId"`
	NginxBase       string          `json:"nginxBase"`
	NginxRoot       string          `json:"nginxRoot"`
	CertRules       []CertRule      `json:"certRules"`
	CertbotImage    string          `json:"certbotImage"`
	DefaultRegistry string          `json:"defaultRegistry"`
	Cleanup         CleanupSchedule `json:"cleanup"`
	// NodeKeyEnc is the SSH private key offered for joining servers.
	NodeKeyEnc string `json:"nodeKeyEnc"`
	// RegistryS3 is set when the built-in registry stores images in a bucket.
	RegistryS3 *S3Storage `json:"registryS3,omitempty"`
	GitHub     *GitHubApp `json:"github,omitempty"`
}

// GitHubApp is the app registered on GitHub for this installation.
type GitHubApp struct {
	ID               int64  `json:"id"`
	Slug             string `json:"slug"`
	Name             string `json:"name"`
	Owner            string `json:"owner"`
	URL              string `json:"url"`
	PrivateKeyEnc    string `json:"privateKeyEnc"`
	WebhookSecretEnc string `json:"webhookSecretEnc"`
}

type S3Storage struct {
	Bucket       string `json:"bucket"`
	Region       string `json:"region"`
	Endpoint     string `json:"endpoint"`
	AccessKey    string `json:"accessKey"`
	SecretKeyEnc string `json:"secretKeyEnc"`
	Folder       string `json:"folder"`
	PathStyle    bool   `json:"pathStyle"`
}

// DatabaseServer is a managed PostgreSQL or Redis server.
type DatabaseServer struct {
	Name string `json:"name"`
	// Engine is postgres or redis; empty means postgres.
	Engine  string `json:"engine,omitempty"`
	Version string `json:"version"`
	// PasswordEnc is the superuser's password, or the one Redis requires.
	PasswordEnc string         `json:"passwordEnc"`
	Created     time.Time      `json:"created"`
	Databases   []Database     `json:"databases"`
	Users       []DatabaseUser `json:"users"`
	// NodeID is the swarm node it runs on; empty means the main server.
	NodeID string `json:"nodeId,omitempty"`
	// Volume holds the data; empty means the name the first servers used.
	Volume  string   `json:"volume,omitempty"`
	Replica *Replica `json:"replica,omitempty"`
	// Pooler is set while PgBouncer runs in front of a PostgreSQL server.
	Pooler *Pooler `json:"pooler,omitempty"`
}

// Replica is a PostgreSQL read replica.
type Replica struct {
	NodeID string `json:"nodeId,omitempty"`
	Volume string `json:"volume"`
}

// Pooler holds the PgBouncer settings.
type Pooler struct {
	PoolMode         string `json:"poolMode"`
	MaxClientConn    int    `json:"maxClientConn"`
	DefaultPoolSize  int    `json:"defaultPoolSize"`
	MinPoolSize      int    `json:"minPoolSize"`
	ReservePoolSize  int    `json:"reservePoolSize"`
	MaxDBConnections int    `json:"maxDbConnections"`
	// Extra is further name = value lines for the [pgbouncer] section.
	Extra string `json:"extra"`
}

type Database struct {
	Name  string `json:"name"`
	Owner string `json:"owner"`
	// Number is the Redis database; PostgreSQL databases have none.
	Number int `json:"number,omitempty"`
}

type DatabaseUser struct {
	Name        string `json:"name"`
	PasswordEnc string `json:"passwordEnc"`
}
