package db

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// Node represents a server (Centurion) in the Gubernator cluster.
type Node struct {
	ID             string            `gorm:"primaryKey;type:varchar(255)" json:"id"`
	IP             string            `gorm:"type:varchar(255);not null" json:"ip"`
	Role           string            `gorm:"type:varchar(50);not null" json:"role"`   // e.g., "manager", "worker"
	Status         string            `gorm:"type:varchar(50);not null" json:"status"` // e.g., "active", "down", "drain"
	LabelsRaw      []byte            `gorm:"type:json" json:"-"`                      // Raw JSON bytes for SQLite storage
	Labels         map[string]string `gorm:"-" json:"labels"`                         // Parsed labels for the application
	CpuPercent     float64           `gorm:"-" json:"cpu_percent"`
	MemUsedBytes   uint64            `gorm:"-" json:"mem_used_bytes"`
	MemTotalBytes  uint64            `gorm:"-" json:"mem_total_bytes"`
	MemPercent     float64           `gorm:"-" json:"mem_percent"`
	DiskUsedBytes  uint64            `gorm:"-" json:"disk_used_bytes"`
	DiskTotalBytes uint64            `gorm:"-" json:"disk_total_bytes"`
	DiskFreeBytes  uint64            `gorm:"-" json:"disk_free_bytes"`
	DiskPercent    float64           `gorm:"-" json:"disk_percent"`
	NetBps         float64           `gorm:"-" json:"net_bps"`
	CaddyStatus    string            `gorm:"type:text" json:"caddy_status"`
	Caddyfile      string            `gorm:"type:text" json:"caddyfile"`
	AuthMismatch   bool              `gorm:"-" json:"auth_mismatch"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

// BeforeSave hook to marshal Labels into LabelsRaw before saving to DB
func (n *Node) BeforeSave(_ *gorm.DB) (err error) {
	if n.Labels == nil {
		n.LabelsRaw = []byte("{}")
		return nil
	}
	bytes, err := json.Marshal(n.Labels)
	if err == nil {
		n.LabelsRaw = bytes
	}
	return err
}

// AfterFind hook to unmarshal LabelsRaw into Labels after reading from DB
func (n *Node) AfterFind(_ *gorm.DB) (err error) {
	if len(n.LabelsRaw) > 0 {
		err = json.Unmarshal(n.LabelsRaw, &n.Labels)
	} else {
		n.Labels = make(map[string]string)
	}
	if err != nil {
		return err
	}
	if n.Labels == nil {
		n.Labels = make(map[string]string)
	}
	// Dynamically populate/ensure fixed system labels are present
	n.Labels["gbnt.node.role"] = n.Role
	if _, exists := n.Labels["gbnt.node.arch"]; !exists || n.Labels["gbnt.node.arch"] == "" {
		n.Labels["gbnt.node.arch"] = DetectArch()
	}
	return nil
}

// ClusterConfig holds global cluster configurations like the join token, API token, cluster domain, and optional module flags.
type ClusterConfig struct {
	ID                   string `gorm:"primaryKey;type:varchar(50)" json:"id"`
	JoinToken            string `gorm:"type:varchar(255);not null" json:"join_token"`
	APIToken             string `gorm:"type:varchar(255)" json:"api_token"`                           // Bearer token for the REST API (port 4000)
	TargetVersion        string `gorm:"type:varchar(50)" json:"target_version"`                       // Target version for cluster auto-update
	ClusterDomain        string `gorm:"type:varchar(255);default:'gbnt.local'" json:"cluster_domain"` // Base internal DNS domain (default: "gbnt.local")
	ModuleSecretsEnabled bool   `gorm:"default:false" json:"module_secrets_enabled"`                  // Optional module: vault-secrets (OpenBao)
	ModuleHAEnabled      bool   `gorm:"default:false" json:"module_ha_enabled"`                       // Optional module: The Senate (Embedded Raft HA)
	VaultRootTokenEnc    string `gorm:"type:text" json:"-"`                                           // AES-256-GCM encrypted OpenBao root token
}

// PraetorianSecret stores AES-256-GCM encrypted secrets managed by The Praetorian Guard (synced to OpenBao KV v2).
type PraetorianSecret struct {
	ID             string    `gorm:"primaryKey;type:varchar(64)" json:"id"`
	Name           string    `gorm:"uniqueIndex;type:varchar(128);not null" json:"name"`
	Description    string    `gorm:"type:varchar(255)" json:"description"`
	Scope          string    `gorm:"type:varchar(128);default:'global'" json:"scope"` // "global" or stack name
	EncryptedValue string    `gorm:"type:text;not null" json:"-"`
	ValueHint      string    `gorm:"type:varchar(64)" json:"value_hint"`
	Version        int       `gorm:"default:1" json:"version"`
	SyncedToBao    bool      `gorm:"default:false" json:"synced_to_bao"`
	CreatedBy      string    `gorm:"type:varchar(128)" json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// VaultAccessToken stores metadata and encrypted values for scoped OpenBao access tokens.
type VaultAccessToken struct {
	ID             string     `gorm:"primaryKey;type:varchar(64)" json:"id"`
	Name           string     `gorm:"uniqueIndex;type:varchar(128);not null" json:"name"`
	Scope          string     `gorm:"type:varchar(128);default:'global'" json:"scope"`
	Policy         string     `gorm:"type:varchar(32);default:'read-only'" json:"policy"` // "read-only" | "read-write"
	TokenHint      string     `gorm:"type:varchar(64)" json:"token_hint"`
	EncryptedToken string     `gorm:"type:text;not null" json:"-"`
	BaoAccessor    string     `gorm:"type:varchar(255)" json:"-"`
	TTL            string     `gorm:"type:varchar(32)" json:"ttl"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	CreatedBy      string     `gorm:"type:varchar(128)" json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// Runtime identifiers for Dual-Runtime (Docker + Unikernel + Hybrid) orchestration.
const (
	RuntimeDocker    = "docker"
	RuntimeUnikernel = "unikernel"
	RuntimeHybrid    = "hybrid"
)

// UnikernelConfig holds unikernel-specific VMM and boot parameters parsed from Compose.
type UnikernelConfig struct {
	Driver      string   `json:"driver,omitempty"`       // default "kraft"
	Platform    string   `json:"platform,omitempty"`     // "qemu", "fc" (firecracker), "xen"
	Arch        string   `json:"arch,omitempty"`         // "x86_64", "arm64"
	VCPUs       int      `json:"vcpus,omitempty"`        // default 1
	Memory      string   `json:"memory,omitempty"`       // e.g. "256M", "512M"
	KVM         string   `json:"kvm,omitempty"`          // "auto", "true", "false"
	Kernel      string   `json:"kernel,omitempty"`       // optional explicit kernel image path
	Initrd      string   `json:"initrd,omitempty"`       // optional initrd/cpio path
	RootfsType  string   `json:"rootfs_type,omitempty"`  // "initrd", "9pfs", "virtiofs", "erofs"
	NetworkMode string   `json:"network_mode,omitempty"` // "bridge", "tap", "user"
	Args        []string `json:"args,omitempty"`         // extra kernel/app boot args
}

// Stack represents a deployed docker-compose environment (Docker, Unikernel, or Hybrid).
type Stack struct {
	ID               string    `gorm:"primaryKey;type:varchar(255)" json:"id"`
	Name             string    `gorm:"type:varchar(255);not null" json:"name"`
	RawComposeFile   string    `gorm:"type:text" json:"raw_compose_file"`
	NodeID           string    `gorm:"type:varchar(255);index" json:"node_id"` // Host/Centurion where this stack is deployed
	Runtime          string    `gorm:"type:varchar(32);default:'docker'" json:"runtime"`
	CurrentRevision  int       `gorm:"default:0" json:"current_revision"`
	LatestRevision   int       `gorm:"default:0" json:"latest_revision"`
	ActiveSlot       string    `gorm:"type:varchar(16)" json:"active_slot"` // "blue", "green", or ""
	RolloutStatus    string    `gorm:"type:varchar(32);default:'idle'" json:"rollout_status"`
	RolloutMessage   string    `gorm:"type:text" json:"rollout_message"`
	PreviewHost      string    `gorm:"type:varchar(255)" json:"preview_host"`
	GitComposeRepo   string    `gorm:"type:varchar(512)" json:"git_compose_repo,omitempty"`
	GitComposeBranch string    `gorm:"type:varchar(128)" json:"git_compose_branch,omitempty"`
	GitComposePath   string    `gorm:"type:varchar(255)" json:"git_compose_path,omitempty"`
	GitComposeAuth   string    `gorm:"type:varchar(128)" json:"git_compose_auth,omitempty"`
	GitComposeCommit string    `gorm:"type:varchar(64)" json:"git_compose_commit,omitempty"`
	WebhookSecret    string    `gorm:"type:varchar(255)" json:"-"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (st *Stack) BeforeSave(_ *gorm.DB) error {
	if st.Runtime == "" {
		st.Runtime = RuntimeDocker
	}
	if st.RolloutStatus == "" {
		st.RolloutStatus = "idle"
	}
	return nil
}

func (st *Stack) AfterFind(_ *gorm.DB) error {
	if st.Runtime == "" {
		st.Runtime = RuntimeDocker
	}
	if st.RolloutStatus == "" {
		st.RolloutStatus = "idle"
	}
	return nil
}

// HealthcheckConfig stores a parsed Docker Compose healthcheck definition.
type HealthcheckConfig struct {
	Test        []string `json:"test,omitempty"`
	Interval    string   `json:"interval,omitempty"`
	Timeout     string   `json:"timeout,omitempty"`
	StartPeriod string   `json:"start_period,omitempty"`
	Retries     int      `json:"retries,omitempty"`
	Disable     bool     `json:"disable,omitempty"`
}

// ContainerOptions are the Compose service keys that only change how the
// container is run. A nil value means the service sets none of them.
type ContainerOptions struct {
	Entrypoint         []string `json:"entrypoint,omitempty"`      // list form, used as is
	EntrypointLine     string   `json:"entrypoint_line,omitempty"` // string form, split like command
	ResetEntrypoint    bool     `json:"reset_entrypoint,omitempty"`
	User               string   `json:"user,omitempty"`
	WorkingDir         string   `json:"working_dir,omitempty"`
	Hostname           string   `json:"hostname,omitempty"`
	CapDrop            []string `json:"cap_drop,omitempty"`
	NoNewPrivileges    bool     `json:"no_new_privileges,omitempty"`
	ExtraHosts         []string `json:"extra_hosts,omitempty"` // "host:ip"
	Tmpfs              []string `json:"tmpfs,omitempty"`
	ShmSize            string   `json:"shm_size,omitempty"`
	Init               bool     `json:"init,omitempty"`
	ReadOnly           bool     `json:"read_only,omitempty"`
	Tty                bool     `json:"tty,omitempty"`
	StdinOpen          bool     `json:"stdin_open,omitempty"`
	StopSignal         string   `json:"stop_signal,omitempty"`
	StopTimeoutSeconds *int     `json:"stop_timeout_seconds,omitempty"`
	Ulimits            []string `json:"ulimits,omitempty"` // "name=soft:hard"
	Sysctls            []string `json:"sysctls,omitempty"` // "key=value"
}

// Service represents a specific service defined inside a Stack.
type Service struct {
	ID                 string             `gorm:"primaryKey;type:varchar(255)" json:"id"`
	StackID            string             `gorm:"type:varchar(255);index;not null" json:"stack_id"`
	Name               string             `gorm:"type:varchar(255);not null" json:"name"`
	Image              string             `gorm:"type:varchar(255);not null" json:"image"`
	Runtime            string             `gorm:"type:varchar(32);default:'docker'" json:"runtime"`
	UnikernelConfigRaw []byte             `gorm:"type:json" json:"-"`
	UnikernelConfig    *UnikernelConfig   `gorm:"-" json:"unikernel_config,omitempty"`
	HealthcheckRaw     []byte             `gorm:"type:text" json:"-"`
	Healthcheck        *HealthcheckConfig `gorm:"-" json:"healthcheck,omitempty"`
	OptionsRaw         []byte             `gorm:"type:text" json:"-"`
	Options            *ContainerOptions  `gorm:"-" json:"options,omitempty"`
	DesiredReplicas    int                `json:"desired_replicas"`
	ConstraintsRaw     []byte             `gorm:"type:json" json:"-"`
	Constraints        []string           `gorm:"-" json:"constraints"`
	PortsRaw           []byte             `gorm:"type:json" json:"-"`
	Ports              []string           `gorm:"-" json:"ports"` // e.g. ["8080:80", "443:443"]
	EnvRaw             []byte             `gorm:"type:json" json:"-"`
	Env                []string           `gorm:"-" json:"env"` // e.g. ["FOO=bar"]
	VolumesRaw         []byte             `gorm:"type:json" json:"-"`
	Volumes            []string           `gorm:"-" json:"volumes"` // e.g. ["/host:/container"]
	DNSRaw             []byte             `gorm:"type:json" json:"-"`
	DNS                []string           `gorm:"-" json:"dns"` // e.g. ["192.168.252.39"]
	DnsSearchRaw       []byte             `gorm:"type:json" json:"-"`
	DnsSearch          []string           `gorm:"-" json:"dns_search"` // e.g. ["gbnt.local", "gbnt"]
	Command            string             `gorm:"type:text" json:"command"`
	CpuLimit           string             `gorm:"type:varchar(50)" json:"cpu_limit"`
	MemoryLimit        string             `gorm:"type:varchar(50)" json:"memory_limit"`
	CpuReservation     string             `gorm:"type:varchar(50)" json:"cpu_reservation"`
	MemoryReservation  string             `gorm:"type:varchar(50)" json:"memory_reservation"`
	CreatedAt          time.Time          `json:"created_at"`
	UpdatedAt          time.Time          `json:"updated_at"`
}

// SLONotificationConfig stores alert delivery channels (Email/SMTP, Webhook) for SLO failures.
type SLONotificationConfig struct {
	ID                 string    `gorm:"primaryKey;type:varchar(50)" json:"id"`
	EnableEmail        bool      `json:"enable_email"`
	SMTPHost           string    `gorm:"type:varchar(255)" json:"smtp_host"`
	SMTPPort           int       `json:"smtp_port"`
	SMTPUser           string    `gorm:"type:varchar(255)" json:"smtp_user"`
	SMTPPass           string    `gorm:"type:varchar(255)" json:"smtp_pass"`
	FromEmail          string    `gorm:"type:varchar(255)" json:"from_email"`
	ToEmail            string    `gorm:"type:varchar(255)" json:"to_email"`
	EnableWebhook      bool      `json:"enable_webhook"`
	WebhookURL         string    `gorm:"type:varchar(1024)" json:"webhook_url"`
	NotifyOnExhaustion bool      `json:"notify_on_exhaustion"`
	NotifyOnBurn       bool      `json:"notify_on_burn"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// Task traffic state constants for Zero-Downtime Blue-Green / Rolling deployments.
const (
	TrafficServing   = "serving"
	TrafficVerifying = "verifying"
	TrafficPreview   = "preview"
	TrafficDraining  = "draining"
	TrafficStandby   = "standby"
)

// Task represents a running container or unikernel instance of a Service assigned to a Node.
type Task struct {
	ID                string    `gorm:"primaryKey;type:varchar(255)" json:"id"`
	ServiceID         string    `gorm:"type:varchar(255);index;not null" json:"service_id"`
	NodeID            string    `gorm:"type:varchar(255);index;not null" json:"node_id"`
	Runtime           string    `gorm:"type:varchar(32);default:'docker'" json:"runtime"`
	Status            string    `gorm:"type:varchar(50);not null" json:"status"` // "pending", "running", "dead"
	Revision          int       `gorm:"default:0" json:"revision"`
	Slot              string    `gorm:"type:varchar(16)" json:"slot"`                            // "blue", "green", ""
	TrafficState      string    `gorm:"type:varchar(24);default:'serving'" json:"traffic_state"` // "serving", "verifying", "preview", "draining", "standby"
	ContainerIP       string    `gorm:"type:varchar(50)" json:"container_ip"`
	ContainerName     string    `gorm:"type:varchar(255)" json:"container_name"`
	CpuLimit          string    `gorm:"type:varchar(50)" json:"cpu_limit"`
	MemoryLimit       string    `gorm:"type:varchar(50)" json:"memory_limit"`
	CpuReservation    string    `gorm:"type:varchar(50)" json:"cpu_reservation"`
	MemoryReservation string    `gorm:"type:varchar(50)" json:"memory_reservation"`
	CpuPercent        float64   `gorm:"-" json:"cpu_percent"`
	MemUsedBytes      uint64    `gorm:"-" json:"mem_used_bytes"`
	Error             string    `gorm:"type:text" json:"error"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// IsServing reports whether this task should receive live production traffic from Caddy/CoreDNS.
// Legacy rows with an empty TrafficState are treated as serving to remain backwards-compatible.
func (t Task) IsServing() bool {
	return t.TrafficState == "" || t.TrafficState == TrafficServing
}

func (t *Task) BeforeSave(_ *gorm.DB) error {
	if t.Runtime == "" {
		t.Runtime = RuntimeDocker
	}
	if t.TrafficState == "" {
		t.TrafficState = TrafficServing
	}
	return nil
}

func (t *Task) AfterFind(_ *gorm.DB) error {
	if t.Runtime == "" {
		t.Runtime = RuntimeDocker
	}
	if t.TrafficState == "" {
		t.TrafficState = TrafficServing
	}
	return nil
}

func (s *Service) BeforeSave(_ *gorm.DB) (err error) {
	if s.Runtime == "" {
		s.Runtime = RuntimeDocker
	}
	marshalField := func(v interface{}, nilVal []byte) []byte {
		if v == nil {
			return nilVal
		}
		b, _ := json.Marshal(v)
		return b
	}
	s.ConstraintsRaw = marshalField(s.Constraints, []byte("[]"))
	s.PortsRaw = marshalField(s.Ports, []byte("[]"))
	s.EnvRaw = marshalField(s.Env, []byte("[]"))
	s.VolumesRaw = marshalField(s.Volumes, []byte("[]"))
	s.DNSRaw = marshalField(s.DNS, []byte("[]"))
	s.DnsSearchRaw = marshalField(s.DnsSearch, []byte("[]"))
	if s.UnikernelConfig != nil {
		s.UnikernelConfigRaw = marshalField(s.UnikernelConfig, []byte("{}"))
	} else {
		s.UnikernelConfigRaw = nil
	}
	if s.Healthcheck != nil {
		s.HealthcheckRaw = marshalField(s.Healthcheck, []byte("{}"))
	} else {
		s.HealthcheckRaw = nil
	}
	if s.Options != nil {
		s.OptionsRaw = marshalField(s.Options, []byte("{}"))
	} else {
		s.OptionsRaw = nil
	}
	return nil
}

func (s *Service) AfterFind(_ *gorm.DB) (err error) {
	if s.Runtime == "" {
		s.Runtime = RuntimeDocker
	}
	unmarshal := func(raw []byte, out interface{}) {
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, out)
		}
	}
	unmarshal(s.ConstraintsRaw, &s.Constraints)
	unmarshal(s.PortsRaw, &s.Ports)
	unmarshal(s.EnvRaw, &s.Env)
	unmarshal(s.VolumesRaw, &s.Volumes)
	unmarshal(s.DNSRaw, &s.DNS)
	unmarshal(s.DnsSearchRaw, &s.DnsSearch)
	if len(s.UnikernelConfigRaw) > 0 && string(s.UnikernelConfigRaw) != "null" && string(s.UnikernelConfigRaw) != "{}" {
		var uk UnikernelConfig
		if err := json.Unmarshal(s.UnikernelConfigRaw, &uk); err == nil {
			s.UnikernelConfig = &uk
		}
	}
	if len(s.HealthcheckRaw) > 0 && string(s.HealthcheckRaw) != "null" && string(s.HealthcheckRaw) != "{}" {
		var hc HealthcheckConfig
		if err := json.Unmarshal(s.HealthcheckRaw, &hc); err == nil {
			s.Healthcheck = &hc
		}
	}
	if len(s.OptionsRaw) > 0 {
		var opts ContainerOptions
		if err := json.Unmarshal(s.OptionsRaw, &opts); err == nil {
			s.Options = &opts
		}
	}
	if s.Constraints == nil {
		s.Constraints = make([]string, 0)
	}
	if s.DNS == nil {
		s.DNS = make([]string, 0)
	}
	if s.DnsSearch == nil {
		s.DnsSearch = make([]string, 0)
	}
	return nil
}

// CustomDNSRecord represents a static user-configured DNS entry in CoreDNS.
type CustomDNSRecord struct {
	ID         string    `gorm:"primaryKey;type:varchar(255)" json:"id"`
	Domain     string    `gorm:"type:varchar(255);not null;index" json:"domain"`
	IP         string    `gorm:"type:varchar(255);not null" json:"ip"`
	RecordType string    `gorm:"type:varchar(10);not null;default:'A'" json:"record_type"` // A, AAAA, CNAME, TXT, PTR
	TTL        int       `gorm:"default:60" json:"ttl"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// LDAPConfig represents an Active Directory or LDAP identity provider.
type LDAPConfig struct {
	ID                 string    `gorm:"primaryKey;type:varchar(50)" json:"id"`
	Name               string    `gorm:"type:varchar(255);not null" json:"name"`
	Enabled            bool      `gorm:"default:true" json:"enabled"`
	Host               string    `gorm:"type:varchar(255);not null" json:"host"`
	Port               int       `gorm:"default:389" json:"port"`
	Security           string    `gorm:"type:varchar(50);default:'none'" json:"security"` // none, tls (LDAPS), starttls
	InsecureSkipVerify bool      `gorm:"default:false" json:"insecure_skip_verify"`
	BindDN             string    `gorm:"type:varchar(255)" json:"bind_dn"`
	BindPassword       string    `gorm:"type:varchar(255)" json:"bind_password"`
	BaseDN             string    `gorm:"type:varchar(255);not null" json:"base_dn"`
	UserFilter         string    `gorm:"type:varchar(255);default:'(&(objectClass=user)(sAMAccountName=%s))'" json:"user_filter"`
	UserAttr           string    `gorm:"type:varchar(50);default:'sAMAccountName'" json:"user_attr"` // sAMAccountName, uid, mail
	GroupBaseDN        string    `gorm:"type:varchar(255)" json:"group_base_dn"`
	GroupFilter        string    `gorm:"type:varchar(255);default:'(&(objectClass=group)(member=%s))'" json:"group_filter"`
	AdminGroupDN       string    `gorm:"type:varchar(255)" json:"admin_group_dn"`
	OperatorGroupDN    string    `gorm:"type:varchar(255)" json:"operator_group_dn"`
	ReadOnlyGroupDN    string    `gorm:"type:varchar(255)" json:"readonly_group_dn"`
	DefaultRole        string    `gorm:"type:varchar(50);default:'readonly'" json:"default_role"` // admin, operator, readonly, none
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// OIDCConfig represents an OpenID Connect / OAuth2 Single Sign-On identity provider.
// Supports Keycloak, Google, GitHub, Microsoft Entra ID, Okta, and any standard OIDC IdP.
type OIDCConfig struct {
	ID           string `gorm:"primaryKey;type:varchar(50)" json:"id"`
	Name         string `gorm:"type:varchar(255);not null" json:"name"`
	ProviderType string `gorm:"type:varchar(50);default:'generic'" json:"provider_type"` // generic, keycloak, google, github, azure, okta
	Enabled      bool   `gorm:"default:true" json:"enabled"`
	IssuerURL    string `gorm:"type:varchar(1000);not null" json:"issuer_url"` // e.g. https://keycloak/realms/master
	ClientID     string `gorm:"type:varchar(500);not null" json:"client_id"`
	ClientSecret string `gorm:"type:varchar(1000);not null" json:"client_secret"`
	RedirectURI  string `gorm:"type:varchar(1000)" json:"redirect_uri"`                         // Auto-detected if empty
	Scopes       string `gorm:"type:varchar(500);default:'openid profile email'" json:"scopes"` // space-separated
	// RBAC Group-to-Role claim mapping
	RoleClaimPath      string    `gorm:"type:varchar(255);default:'groups'" json:"role_claim_path"` // JWT claim containing groups: "groups", "roles", "realm_access.roles"
	AdminClaim         string    `gorm:"type:varchar(500)" json:"admin_claim"`                      // group/role value → admin
	OperatorClaim      string    `gorm:"type:varchar(500)" json:"operator_claim"`                   // group/role value → operator
	ReadOnlyClaim      string    `gorm:"type:varchar(500)" json:"readonly_claim"`                   // group/role value → readonly
	DefaultRole        string    `gorm:"type:varchar(50);default:'readonly'" json:"default_role"`   // fallback role if no group matched
	InsecureSkipVerify bool      `gorm:"default:false" json:"insecure_skip_verify"`                 // Skip TLS cert verification (dev only)
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type LocalUser struct {
	ID                  string     `gorm:"primaryKey;type:varchar(50)" json:"id"`
	Username            string     `gorm:"type:varchar(100);uniqueIndex;not null" json:"username"`
	PasswordHash        string     `gorm:"type:varchar(255);not null" json:"-"`
	DisplayName         string     `gorm:"type:varchar(255)" json:"display_name"`
	Email               string     `gorm:"type:varchar(255)" json:"email"`
	Role                string     `gorm:"type:varchar(50);default:'readonly'" json:"role"` // admin, operator, readonly, auditor
	Enabled             bool       `gorm:"default:true" json:"enabled"`
	MFAEnabled          bool       `gorm:"default:false" json:"mfa_enabled"`
	MFASecret           string     `gorm:"type:varchar(255)" json:"-"`
	MFABackupCodes      string     `gorm:"type:text" json:"-"`
	FailedLoginAttempts int        `gorm:"default:0" json:"failed_login_attempts"`
	LockedUntil         *time.Time `json:"locked_until,omitempty"`
	PasswordChangedAt   *time.Time `json:"password_changed_at,omitempty"`
	LastLogin           *time.Time `json:"last_login,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// AuditLog represents a security event or user access log entry with cryptographic tamper-evidence.
type AuditLog struct {
	ID        string    `gorm:"primaryKey;type:varchar(50)" json:"id"`
	Timestamp time.Time `gorm:"index;not null" json:"timestamp"`
	Username  string    `gorm:"type:varchar(100);index;not null" json:"username"`
	Provider  string    `gorm:"type:varchar(50);default:'LOCAL'" json:"provider"` // LOCAL, ACTIVE_DIRECTORY, OIDC
	IPAddress string    `gorm:"type:varchar(50)" json:"ip_address"`
	Action    string    `gorm:"type:varchar(100);index;not null" json:"action"`   // LOGIN_SUCCESS, LOGIN_FAILED, STACK_DEPLOY, etc.
	Status    string    `gorm:"type:varchar(50);default:'SUCCESS'" json:"status"` // SUCCESS, FAILURE
	Details   string    `gorm:"type:text" json:"details"`
	PrevHash  string    `gorm:"type:varchar(64)" json:"prev_hash"`
	Hash      string    `gorm:"type:varchar(64);index" json:"hash"`
}

// SecurityConfig stores cluster-wide security policies, MFA enforcement, and SIEM forwarding settings.
type SecurityConfig struct {
	ID                        string    `gorm:"primaryKey;type:varchar(50)" json:"id"`
	MFAEnforced               bool      `gorm:"default:false" json:"mfa_enforced"`
	MFAEnforcePrivileged      bool      `gorm:"default:false" json:"mfa_enforce_privileged"`
	MaxFailedLogins           int       `gorm:"default:5" json:"max_failed_logins"`
	LockoutDurationMinutes    int       `gorm:"default:15" json:"lockout_duration_minutes"`
	PasswordMinLength         int       `gorm:"default:12" json:"password_min_length"`
	PasswordRequireComplexity bool      `gorm:"default:true" json:"password_require_complexity"`
	SessionTimeoutMinutes     int       `gorm:"default:15" json:"session_timeout_minutes"`
	SIEMEnabled               bool      `gorm:"default:false" json:"siem_enabled"`
	SIEMHost                  string    `gorm:"type:varchar(255)" json:"siem_host"`
	SIEMPort                  int       `gorm:"default:514" json:"siem_port"`
	SIEMProtocol              string    `gorm:"type:varchar(10);default:'UDP'" json:"siem_protocol"`   // UDP, TCP, TLS
	SIEMFormat                string    `gorm:"type:varchar(20);default:'RFC5424'" json:"siem_format"` // RFC5424, CEF, JSON
	UpdatedAt                 time.Time `json:"updated_at"`
}

// StorageVolume represents a discovered persistent volume or bind mount.
type StorageVolume struct {
	ID            string    `gorm:"primaryKey;type:varchar(100)" json:"id"`
	Name          string    `gorm:"type:varchar(255);not null" json:"name"`
	Type          string    `gorm:"type:varchar(50);not null" json:"type"` // "shared_pool", "docker_named", "host_bind"
	Driver        string    `gorm:"type:varchar(50);default:'local'" json:"driver"`
	SourcePath    string    `gorm:"type:text;not null" json:"source_path"`
	TargetPath    string    `gorm:"type:text" json:"target_path"`
	StackID       string    `gorm:"type:varchar(255);index" json:"stack_id"`
	StackName     string    `gorm:"type:varchar(255)" json:"stack_name"`
	ServiceName   string    `gorm:"type:varchar(255)" json:"service_name"`
	NodeID        string    `gorm:"type:varchar(255);default:'all'" json:"node_id"`
	NodeIP        string    `gorm:"type:varchar(50)" json:"node_ip"`
	NodeHostname  string    `gorm:"type:varchar(100)" json:"node_hostname"`
	NodeRole      string    `gorm:"type:varchar(50)" json:"node_role"`
	SizeBytes     int64     `json:"size_bytes"`
	SizeFormatted string    `gorm:"-" json:"size_formatted"`
	IsShared      bool      `json:"is_shared"`
	LastScannedAt time.Time `json:"last_scanned_at"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// Backup represents a point-in-time compressed archive of a volume or stack.
type Backup struct {
	ID             string     `gorm:"primaryKey;type:varchar(50)" json:"id"`
	Name           string     `gorm:"type:varchar(255);not null" json:"name"`
	StackID        string     `gorm:"type:varchar(255);index" json:"stack_id"`
	StackName      string     `gorm:"type:varchar(255)" json:"stack_name"`
	VolumeName     string     `gorm:"type:varchar(255)" json:"volume_name"`
	SourcePath     string     `gorm:"type:text" json:"source_path"`
	FilePath       string     `gorm:"type:text;not null" json:"file_path"`
	SizeBytes      int64      `json:"size_bytes"`
	SizeFormatted  string     `gorm:"-" json:"size_formatted"`
	SHA256         string     `gorm:"type:varchar(64)" json:"sha256"`
	Status         string     `gorm:"type:varchar(50);default:'completed'" json:"status"` // completed, failed, in_progress
	IsEncrypted    bool       `gorm:"default:false" json:"is_encrypted"`
	EncryptionAlgo string     `gorm:"type:varchar(50);default:''" json:"encryption_algo"`
	IsScheduled    bool       `json:"is_scheduled"`
	ScheduleID     string     `gorm:"type:varchar(50)" json:"schedule_id"`
	ErrorMessage   string     `gorm:"type:text" json:"error_message,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
}

// BackupSchedule defines an automated periodic backup policy.
type BackupSchedule struct {
	ID                   string     `gorm:"primaryKey;type:varchar(50)" json:"id"`
	Name                 string     `gorm:"type:varchar(255);not null" json:"name"`
	CronExpression       string     `gorm:"type:varchar(100);not null" json:"cron_expression"`   // e.g. "0 3 * * *" (Daily 3 AM)
	TargetType           string     `gorm:"type:varchar(50);default:'stack'" json:"target_type"` // "stack", "volume", "all"
	TargetID             string     `gorm:"type:varchar(255)" json:"target_id"`                  // StackID, VolumeName, or "all"
	TargetName           string     `gorm:"type:varchar(255)" json:"target_name"`
	DestinationPath      string     `gorm:"type:text" json:"destination_path"` // Destination directory for backup archives
	RetentionCount       int        `gorm:"default:7" json:"retention_count"`  // Keep last N backups
	PauseContainers      bool       `gorm:"default:true" json:"pause_containers"`
	Enabled              bool       `gorm:"default:true" json:"enabled"`
	Encrypted            bool       `gorm:"default:false" json:"encrypted"`
	EncryptionPassphrase string     `gorm:"type:varchar(255)" json:"encryption_passphrase,omitempty"`
	LastRunAt            *time.Time `json:"last_run_at,omitempty"`
	NextRunAt            *time.Time `json:"next_run_at,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

// StoragePool represents a shared filesystem storage mount.
type StoragePool struct {
	ID        string    `gorm:"primaryKey;type:varchar(50)" json:"id"`
	Name      string    `gorm:"type:varchar(255);not null" json:"name"`
	Path      string    `gorm:"type:text;not null" json:"path"`  // e.g. "/var/contenedores"
	FSType    string    `gorm:"type:varchar(50)" json:"fs_type"` // nfs, glusterfs, local, etc.
	IsActive  bool      `gorm:"default:true" json:"is_active"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// StorageMount represents a managed /etc/fstab filesystem mount (NFS, S3, Samba, GlusterFS, etc.).
type StorageMount struct {
	ID              string    `gorm:"primaryKey;type:varchar(50)" json:"id"`
	Name            string    `gorm:"type:varchar(255);not null" json:"name"`
	Device          string    `gorm:"type:text;not null" json:"device"`         // e.g. "192.168.1.50:/share", "//nas/samba", "s3fs#my-bucket"
	MountPoint      string    `gorm:"type:text;not null" json:"mount_point"`    // e.g. "/var/contenedores", "/mnt/s3-models"
	FSType          string    `gorm:"type:varchar(50);not null" json:"fs_type"` // "nfs", "nfs4", "cifs", "fuse.s3fs", "rclone", "ext4", "glusterfs"
	Options         string    `gorm:"type:text" json:"options"`                 // e.g. "rw,_netdev,rsize=1048576"
	Dump            int       `gorm:"default:0" json:"dump"`
	Pass            int       `gorm:"default:0" json:"pass"`
	TargetNode      string    `gorm:"type:varchar(255);default:'all'" json:"target_node"` // "all" or specific NodeID
	CredentialsFile string    `gorm:"type:text" json:"credentials_file,omitempty"`
	AutoMount       bool      `gorm:"default:true" json:"auto_mount"`
	Status          string    `gorm:"type:varchar(50);default:'unmounted'" json:"status"` // "mounted", "unmounted", "error"
	IsActive        bool      `gorm:"default:true" json:"is_active"`
	ErrorMessage    string    `gorm:"type:text" json:"error_message,omitempty"`
	Description     string    `gorm:"type:text" json:"description"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// ManagedGlusterVolume persists cluster GlusterFS configuration.
type ManagedGlusterVolume struct {
	Name         string    `gorm:"primaryKey;type:varchar(100)" json:"name"`
	Type         string    `gorm:"type:varchar(50);default:'Replicate'" json:"type"`
	ReplicaCount int       `gorm:"default:3" json:"replica_count"`
	ArbiterCount int       `gorm:"default:0" json:"arbiter_count"`
	BricksJSON   string    `gorm:"type:text" json:"bricks_json"`
	MountPoint   string    `gorm:"type:text" json:"mount_point"`
	AutoMounted  bool      `gorm:"default:true" json:"auto_mounted"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// DataPlacement remembers that a node holds the local volumes of a service.
type DataPlacement struct {
	StackName   string    `gorm:"primaryKey;type:varchar(255)" json:"stack_name"`
	ServiceName string    `gorm:"primaryKey;type:varchar(255)" json:"service_name"`
	NodeID      string    `gorm:"primaryKey;type:varchar(255)" json:"node_id"`
	LastSeenAt  time.Time `json:"last_seen_at"`
}

// DirectoryEntry represents a file or folder discovered in a storage directory.
type DirectoryEntry struct {
	Name          string    `json:"name"`
	Path          string    `json:"path"`
	IsDir         bool      `json:"is_dir"`
	SizeBytes     int64     `json:"size_bytes"`
	SizeFormatted string    `json:"size_formatted"`
	Permissions   string    `json:"permissions"`
	ModTime       time.Time `json:"mod_time"`
	NodeID        string    `json:"node_id,omitempty"`
}

// SecurityPolicy defines the cluster admission gatekeeper rules.
type SecurityPolicy struct {
	ID                string    `gorm:"primaryKey;type:varchar(50)" json:"id"`
	Name              string    `gorm:"type:varchar(255);not null" json:"name"`
	EnforceSignatures string    `gorm:"type:varchar(50);default:'audit'" json:"enforce_signatures"` // 'disabled', 'audit', 'enforce'
	BlockCVESeverity  string    `gorm:"type:varchar(50);default:'none'" json:"block_cve_severity"`  // 'none', 'critical', 'high', 'medium'
	AllowUnfixedCVE   bool      `gorm:"default:true" json:"allow_unfixed_cve"`
	TrustedRegistries string    `gorm:"type:text" json:"trusted_registries"` // JSON array
	UpdatedAt         time.Time `json:"updated_at"`
}

// TrustedSigningKey represents a trusted public signing key for Cosign image verification.
type TrustedSigningKey struct {
	ID            string    `gorm:"primaryKey;type:varchar(50)" json:"id"`
	Name          string    `gorm:"type:varchar(255);not null" json:"name"`
	PublicKeyPEM  string    `gorm:"type:text;not null" json:"public_key_pem"`
	PrivateKeyPEM string    `gorm:"type:text" json:"-"`
	HasPrivateKey bool      `gorm:"-" json:"has_private_key"`
	KeyType       string    `gorm:"type:varchar(50);default:'cosign-ecdsa'" json:"key_type"`
	IsDefault     bool      `gorm:"default:false" json:"is_default"`
	CreatedAt     time.Time `json:"created_at"`
}

// ImageScan represents an image vulnerability scan report.
type ImageScan struct {
	ID              string     `gorm:"primaryKey;type:varchar(50)" json:"id"`
	ImageName       string     `gorm:"type:varchar(255);not null;index" json:"image_name"`
	ImageDigest     string     `gorm:"type:varchar(255)" json:"image_digest"`
	ScannedAt       time.Time  `json:"scanned_at"`
	CriticalCount   int        `gorm:"default:0" json:"critical_count"`
	HighCount       int        `gorm:"default:0" json:"high_count"`
	MediumCount     int        `gorm:"default:0" json:"medium_count"`
	LowCount        int        `gorm:"default:0" json:"low_count"`
	TotalCount      int        `gorm:"default:0" json:"total_count"`
	SignatureStatus string     `gorm:"type:varchar(50);default:'unsigned'" json:"signature_status"` // 'verified', 'unsigned', 'invalid'
	SignatureSigner string     `gorm:"type:varchar(255)" json:"signature_signer,omitempty"`
	SignedAt        *time.Time `json:"signed_at,omitempty"`
	HostsRaw        []byte     `gorm:"type:json" json:"-"`
	Hosts           []string   `gorm:"-" json:"hosts"`
	ServicesRaw     []byte     `gorm:"type:json" json:"-"`
	Services        []string   `gorm:"-" json:"services"`
	InUse           bool       `gorm:"-" json:"in_use"`
}

func (s *ImageScan) BeforeSave(_ *gorm.DB) (err error) {
	marshalField := func(v interface{}, nilVal []byte) []byte {
		if v == nil {
			return nilVal
		}
		b, _ := json.Marshal(v)
		return b
	}
	s.HostsRaw = marshalField(s.Hosts, []byte("[]"))
	s.ServicesRaw = marshalField(s.Services, []byte("[]"))
	return nil
}

func (s *ImageScan) AfterFind(_ *gorm.DB) (err error) {
	if len(s.HostsRaw) > 0 {
		_ = json.Unmarshal(s.HostsRaw, &s.Hosts)
	}
	if s.Hosts == nil {
		s.Hosts = make([]string, 0)
	}
	if len(s.ServicesRaw) > 0 {
		_ = json.Unmarshal(s.ServicesRaw, &s.Services)
	}
	if s.Services == nil {
		s.Services = make([]string, 0)
	}
	return nil
}

// ImageVulnerability represents an individual CVE found during an image scan.
type ImageVulnerability struct {
	ID               string  `gorm:"primaryKey;type:varchar(50)" json:"id"`
	ScanID           string  `gorm:"type:varchar(50);index;not null" json:"scan_id"`
	CVEID            string  `gorm:"type:varchar(50);index;not null" json:"cve_id"`
	PackageName      string  `gorm:"type:varchar(255);not null" json:"package_name"`
	InstalledVersion string  `gorm:"type:varchar(100);not null" json:"installed_version"`
	FixedVersion     string  `gorm:"type:varchar(100)" json:"fixed_version,omitempty"`
	Severity         string  `gorm:"type:varchar(50);not null" json:"severity"` // 'CRITICAL', 'HIGH', 'MEDIUM', 'LOW'
	CVSSScore        float64 `json:"cvss_score"`
	Title            string  `gorm:"type:varchar(255)" json:"title"`
	Description      string  `gorm:"type:text" json:"description"`
	PrimaryURL       string  `gorm:"type:varchar(1024)" json:"primary_url"`
}

// ImageSBOM represents a Software Bill of Materials for a container image.
type ImageSBOM struct {
	ID           string    `gorm:"primaryKey;type:varchar(50)" json:"id"`
	ScanID       string    `gorm:"type:varchar(50);index;not null" json:"scan_id"`
	ImageName    string    `gorm:"type:varchar(255);not null" json:"image_name"`
	Format       string    `gorm:"type:varchar(50);default:'cyclonedx-json'" json:"format"`
	PackageCount int       `gorm:"default:0" json:"package_count"`
	RawSBOMJSON  string    `gorm:"type:longtext" json:"raw_sbom_json"`
	GeneratedAt  time.Time `json:"generated_at"`
}

// ManagedWAFConfig stores global Web Application Firewall settings, rule toggles, and IP lists.
type ManagedWAFConfig struct {
	ID                     string    `gorm:"primaryKey;type:varchar(50)" json:"id"`               // "default"
	Enabled                bool      `gorm:"default:false" json:"enabled"`                        // Master Switch
	Mode                   string    `gorm:"type:varchar(20);default:'enforce'" json:"mode"`      // "enforce" or "detection"
	ParanoiaLevel          int       `gorm:"default:1" json:"paranoia_level"`                     // 1 to 4
	BlockSQLi              bool      `gorm:"default:true" json:"block_sqli"`                      // SQL Injection
	BlockXSS               bool      `gorm:"default:true" json:"block_xss"`                       // Cross-Site Scripting
	BlockRCE               bool      `gorm:"default:true" json:"block_rce"`                       // Remote Code Execution & Log4j
	BlockLFI               bool      `gorm:"default:true" json:"block_lfi"`                       // Path Traversal / LFI
	BlockScanners          bool      `gorm:"default:true" json:"block_scanners"`                  // Malicious Scanners & Bots
	BlockSSRF              bool      `gorm:"default:true" json:"block_ssrf"`                      // OWASP A10 / CRS-934 SSRF & Cloud Metadata
	BlockXXE               bool      `gorm:"default:true" json:"block_xxe"`                       // OWASP A03 / CRS-933/944 XXE, SSTI & Prototype Pollution
	BlockNoSQLi            bool      `gorm:"default:true" json:"block_nosqli"`                    // OWASP A03 NoSQL Injection ($ne/$where/$gt)
	EnforceHTTPMethods     bool      `gorm:"default:true" json:"enforce_http_methods"`            // OWASP CRS-911 Block TRACE/TRACK/CONNECT
	InjectSecureHeaders    bool      `gorm:"default:true" json:"inject_secure_headers"`           // OWASP Secure Headers (HSTS, CSP, nosniff, X-Frame, Referrer)
	CSPMode                string    `gorm:"type:varchar(20);default:'balanced'" json:"csp_mode"` // "off", "balanced", "strict"
	LLMShieldEnabled       bool      `gorm:"default:false" json:"llm_shield_enabled"`             // OWASP LLM Top 10 (Prompt Injection / PII / Model DoS)
	RateLimitEnabled       bool      `gorm:"default:false" json:"rate_limit_enabled"`
	RateLimitRPS           int       `gorm:"default:50" json:"rate_limit_rps"`
	WhitelistedIPs         string    `gorm:"type:text" json:"whitelisted_ips"`
	BlacklistedIPs         string    `gorm:"type:text" json:"blacklisted_ips"`
	TotalRequestsEvaluated int64     `gorm:"default:0" json:"total_requests_evaluated"`
	TotalBlockedAttacks    int64     `gorm:"default:0" json:"total_blocked_attacks"`
	UpdatedAt              time.Time `json:"updated_at"`
}

// ManagedRouteWAF stores route-level WAF enable/disable overrides ("a mano" or from Compose labels).
type ManagedRouteWAF struct {
	Host         string    `gorm:"primaryKey;type:varchar(255)" json:"host"`               // e.g. "app.gbnt.local"
	Enabled      bool      `gorm:"default:true" json:"enabled"`                            // Route-specific active state
	Mode         string    `gorm:"type:varchar(20);default:'enforce'" json:"mode"`         // "enforce" or "detection"
	OverriddenBy string    `gorm:"type:varchar(50);default:'manual'" json:"overridden_by"` // "manual" or "compose_label"
	UpdatedAt    time.Time `json:"updated_at"`
}

// WAFSecurityEvent logs individual intercepted attacks with attack vector and rule information.
type WAFSecurityEvent struct {
	ID         string    `gorm:"primaryKey;type:varchar(50)" json:"id"`
	Timestamp  time.Time `gorm:"index" json:"timestamp"`
	ClientIP   string    `gorm:"type:varchar(100)" json:"client_ip"`
	Host       string    `gorm:"type:varchar(255);index" json:"host"`
	URI        string    `gorm:"type:text" json:"uri"`
	Method     string    `gorm:"type:varchar(20)" json:"method"`
	UserAgent  string    `gorm:"type:text" json:"user_agent"`
	AttackType string    `gorm:"type:varchar(50);index" json:"attack_type"` // "SQLI", "XSS", "RCE", "LFI", "SCANNER", "IP_BLOCK"
	RuleID     string    `gorm:"type:varchar(50)" json:"rule_id"`
	Severity   string    `gorm:"type:varchar(20)" json:"severity"` // "CRITICAL", "HIGH", "MEDIUM", "LOW"
	Action     string    `gorm:"type:varchar(20)" json:"action"`   // "BLOCKED", "AUDITED"
	Details    string    `gorm:"type:text" json:"details"`
}

// GitVolumeSnapshot freezes the exact commit metadata of a Git-backed volume inside a StackRevision.
type GitVolumeSnapshot struct {
	Service     string    `json:"service"`
	Repo        string    `json:"repo"`
	Branch      string    `json:"branch"`
	Path        string    `json:"path"`
	Subpath     string    `json:"subpath,omitempty"`
	Strategy    string    `json:"strategy"` // "release-dir" or "inplace"
	CommitSHA   string    `json:"commit_sha"`
	CommitMsg   string    `json:"commit_msg"`
	Author      string    `json:"author,omitempty"`
	ReleasePath string    `json:"release_path,omitempty"`
	SyncedAt    time.Time `json:"synced_at"`
}

// StackRevision stores an immutable snapshot of a Stack deployment for Rollback/Rollforward.
type StackRevision struct {
	ID              string              `gorm:"primaryKey;type:varchar(64)" json:"id"`
	StackID         string              `gorm:"type:varchar(255);index;not null" json:"stack_id"`
	StackName       string              `gorm:"type:varchar(255);index;not null" json:"stack_name"`
	RevisionNumber  int                 `gorm:"index;not null" json:"revision_number"`
	ParentRevision  int                 `gorm:"default:0" json:"parent_revision"`
	ComposeRaw      string              `gorm:"type:text" json:"compose_raw"`
	ComposeSHA256   string              `gorm:"type:varchar(64)" json:"compose_sha256"`
	ImageDigestsRaw []byte              `gorm:"type:json" json:"-"`
	ImageDigests    map[string]string   `gorm:"-" json:"image_digests"`
	GitSnapshotsRaw []byte              `gorm:"type:json" json:"-"`
	GitSnapshots    []GitVolumeSnapshot `gorm:"-" json:"git_snapshots"`
	Strategy        string              `gorm:"type:varchar(32)" json:"strategy"`
	Slot            string              `gorm:"type:varchar(16)" json:"slot"`
	Status          string              `gorm:"type:varchar(32);default:'active'" json:"status"` // active, superseded, standby, failed, rolled_back
	TriggerSource   string              `gorm:"type:varchar(32)" json:"trigger_source"`          // deploy, redeploy, rollback, rollforward, git-sync, image-update, compose-git
	Actor           string              `gorm:"type:varchar(128)" json:"actor"`
	ChangeNote      string              `gorm:"type:text" json:"change_note"`
	CreatedAt       time.Time           `json:"created_at"`
}

func (r *StackRevision) BeforeSave(_ *gorm.DB) error {
	if r.ImageDigests == nil {
		r.ImageDigestsRaw = []byte("{}")
	} else if b, err := json.Marshal(r.ImageDigests); err == nil {
		r.ImageDigestsRaw = b
	}
	if r.GitSnapshots == nil {
		r.GitSnapshotsRaw = []byte("[]")
	} else if b, err := json.Marshal(r.GitSnapshots); err == nil {
		r.GitSnapshotsRaw = b
	}
	return nil
}

func (r *StackRevision) AfterFind(_ *gorm.DB) error {
	r.ImageDigests = make(map[string]string)
	if len(r.ImageDigestsRaw) > 0 {
		_ = json.Unmarshal(r.ImageDigestsRaw, &r.ImageDigests)
	}
	r.GitSnapshots = make([]GitVolumeSnapshot, 0)
	if len(r.GitSnapshotsRaw) > 0 {
		_ = json.Unmarshal(r.GitSnapshotsRaw, &r.GitSnapshots)
	}
	return nil
}

// GitCredential stores AES-256-GCM encrypted Git authentication credentials referenced by alias in gbnt.git.auth.
type GitCredential struct {
	ID              string    `gorm:"primaryKey;type:varchar(64)" json:"id"`
	Name            string    `gorm:"type:varchar(128);uniqueIndex;not null" json:"name"`
	AuthType        string    `gorm:"type:varchar(32);not null" json:"auth_type"` // "https_token" or "ssh_key"
	Username        string    `gorm:"type:varchar(128)" json:"username"`
	EncryptedSecret string    `gorm:"type:text;not null" json:"-"`
	SecretHint      string    `gorm:"type:varchar(64)" json:"secret_hint"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// RegistryCredential stores AES-256-GCM encrypted Docker Registry credentials (Docker Hub, Local, GHCR, Harbor, GitLab, Custom).
type RegistryCredential struct {
	ID              string    `gorm:"primaryKey;type:varchar(64)" json:"id"`
	Name            string    `gorm:"type:varchar(128);uniqueIndex;not null" json:"name"`
	RegistryURL     string    `gorm:"type:varchar(255);not null" json:"registry_url"` // e.g. "docker.io", "registry.gbnt.local", "localhost:5000"
	Provider        string    `gorm:"type:varchar(32);not null" json:"provider"`      // "dockerhub", "local", "ghcr", "harbor", "gitlab", "custom"
	Username        string    `gorm:"type:varchar(128)" json:"username"`
	EncryptedSecret string    `gorm:"type:text" json:"-"`
	SecretHint      string    `gorm:"type:varchar(64)" json:"secret_hint"`
	InsecureHTTP    bool      `gorm:"default:false" json:"insecure_http"`
	IsDefault       bool      `gorm:"default:false" json:"is_default"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}
