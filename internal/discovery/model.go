// Package discovery observes local Linux infrastructure without initiating
// remote probes, making changes or reading application configuration files.
package discovery

// Snapshot omits process arguments, raw labels, environment, log lines, peers,
// credentials and bind source paths. The next timer run is for display only.
type Snapshot struct {
	SchemaVersion int         `json:"schemaVersion"`
	Host          string      `json:"host"`
	OS            string      `json:"os"`
	Arch          string      `json:"arch"`
	Role          string      `json:"role"`
	Docker        bool        `json:"docker"` // True only for a complete local container inventory.
	Containers    []Container `json:"containers"`
	Maintenance   Maintenance `json:"maintenance"`
	Tailscale     Tailscale   `json:"tailscale"`
	Issues        []string    `json:"issues"` // Stable identifiers for incomplete observations.
}

// Owner is evidence for operator review, never authority to take control.
type Container struct {
	Name                  string   `json:"name"`
	ID                    string   `json:"id"`
	Image                 string   `json:"image"`
	ImageID               string   `json:"imageId"`
	Kind                  string   `json:"kind"`  // portainer, agent, traefik or other
	Owner                 string   `json:"owner"` // stacksmith, portainer, compose or unknown
	Project               string   `json:"project,omitempty"`
	Service               string   `json:"service,omitempty"`
	ConfigHash            string   `json:"configHash,omitempty"`
	State                 string   `json:"state"`
	Health                string   `json:"health,omitempty"`
	Networks              []string `json:"networks"`
	Volumes               []string `json:"volumes"`
	Ports                 []Port   `json:"ports"`
	Capabilities          []string `json:"capabilities"` // Explicit additions, not the effective set.
	Privileged            bool     `json:"privileged"`
	HostNetwork           bool     `json:"hostNetwork"`
	DockerSocket          bool     `json:"dockerSocket"`
	WritableHostRoot      bool     `json:"writableHostRoot"`
	ReadOnly              bool     `json:"readOnly"`
	AgentSecret           bool     `json:"agentSecret"` // Presence only, never the value.
	InsecureAPI           bool     `json:"insecureApi"`
	DashboardRoute        bool     `json:"dashboardRoute"`
	DashboardGuardUnknown bool     `json:"dashboardGuardUnknown"`
}

type Port struct {
	HostIP        string `json:"hostIp"`
	HostPort      int    `json:"hostPort"`
	ContainerPort int    `json:"containerPort"`
	Protocol      string `json:"protocol"`
}

type Maintenance struct {
	Installed           bool     `json:"installed"` // At least one implementation artifact was found.
	TimerKnown          bool     `json:"timerKnown"`
	Enabled             bool     `json:"enabled"`
	Active              bool     `json:"active"`
	TimerFileState      string   `json:"timerFileState,omitempty"`
	TimerState          string   `json:"timerState,omitempty"`
	NextRunKnown        bool     `json:"nextRunKnown"`
	NextRun             string   `json:"nextRun,omitempty"` // UTC, RFC3339. Empty and known means none.
	Schedule            string   `json:"schedule,omitempty"`
	RandomDelay         string   `json:"randomDelay,omitempty"`
	ServiceState        string   `json:"serviceState,omitempty"`
	ServiceResult       string   `json:"serviceResult,omitempty"`
	ScriptSHA256        string   `json:"scriptSha256,omitempty"`
	ConfigKnown         bool     `json:"configKnown"`
	Core                bool     `json:"core"`
	ProjectAccess       string   `json:"projectAccess,omitempty"`
	Project             string   `json:"project,omitempty"`
	StatusURL           string   `json:"statusUrl,omitempty"`
	PortainerAutoUpdate bool     `json:"portainerAutoUpdate"`
	Pending             []string `json:"pending"`
	History             []string `json:"history,omitempty"` // Components with completed records only.
}

type Tailscale struct {
	Known        bool     `json:"known"`
	Connected    bool     `json:"connected"`
	IPs          []string `json:"ips"`
	ServeKnown   bool     `json:"serveKnown"`
	ServeTCP     []int    `json:"serveTcp"`
	AgentForward bool     `json:"agentForward"`
	AgentFunnel  bool     `json:"agentFunnel"`
}

type Finding struct {
	ID         string `json:"id"`
	Severity   string `json:"severity"`
	Status     string `json:"status"`
	Message    string `json:"message"`
	Resource   string `json:"resource"`
	Remediable bool   `json:"remediable"`
}
