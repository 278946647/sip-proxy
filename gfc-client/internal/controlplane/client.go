package controlplane

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type ClientState struct {
	DeviceID       int    `json:"device_id"`
	DeviceKey      string `json:"device_key"`
	ClientToken    string `json:"client_token"`
	LineID         int    `json:"line_id"`
	TID            string `json:"tid"`
	AppliedVersion string `json:"applied_version,omitempty"`
}

type ConfigBundle struct {
	Version string         `json:"version"`
	Payload map[string]any `json:"payload"`
}

type Client struct {
	servers   []string
	token     string
	activeIdx int
	http      *http.Client
}

func New(servers []string, token string) (*Client, error) {
	normalized := normalizeURLs(servers)
	if len(normalized) == 0 {
		return nil, fmt.Errorf("no control plane URL configured")
	}
	return &Client{
		servers: normalized,
		token:   token,
		http:    &http.Client{Timeout: 30 * time.Second},
	}, nil
}

func normalizeURLs(urls []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, u := range urls {
		u = strings.TrimSpace(u)
		u = strings.TrimRight(u, "/")
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

func (c *Client) ActiveServer() string {
	return c.servers[c.activeIdx]
}

func (c *Client) Token() string {
	return c.token
}

// Artifact mirrors control-plane RuntimeArtifactOut for client OTA.
type Artifact struct {
	ID        int    `json:"id"`
	Version   string `json:"version"`
	Arch      string `json:"arch"`
	Filename  string `json:"filename"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	Notes     string `json:"notes,omitempty"`
}

func (c *Client) ListArtifacts(arch string) ([]Artifact, error) {
	path := "/clients/artifacts"
	if strings.TrimSpace(arch) != "" {
		path += "?arch=" + strings.TrimSpace(arch)
	}
	var out []Artifact
	if err := c.requestJSON("GET", path, nil, true, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) CheckReachable() bool {
	_, err := c.request("GET", "/health", nil, false)
	return err == nil
}

func (c *Client) Activate(lineCode, deviceName, lanMAC, deviceID, proxyMode, agentVersion string) (*ClientState, error) {
	body := map[string]any{
		"line_code_b32": lineCode,
		"device_name":   deviceName,
		"lan_mac":       lanMAC,
		"device_id":     deviceID,
		"proxy_mode":    proxyMode,
		"agent_version": agentVersion,
	}
	var resp ClientState
	if err := c.requestJSON("POST", "/clients/activate", body, false, &resp); err != nil {
		return nil, err
	}
	c.token = resp.ClientToken
	return &resp, nil
}

// PingResult 是盒子无 token 时免鉴权保活探针 /clients/ping 的响应。
// status: retired=命中未认领墓碑(仅保活) / claimed=已认领(下发 token 恢复管理) / unknown=平台无记录
type PingResult struct {
	Status      string `json:"status"`
	DeviceKey   string `json:"device_key"`
	LastSeenAt  string `json:"last_seen_at,omitempty"`
	DeviceID    int    `json:"device_id,omitempty"`
	ClientToken string `json:"client_token,omitempty"`
	ServerTime  string `json:"server_time,omitempty"`
	Message     string `json:"message,omitempty"`
}

// Ping 是盒子无 token 时的生命线：免鉴权上报 device_key，让平台感知设备在线；
// 若管理员已认领则平台下发新 token，盒子写入 state 后即恢复管理通道。
func (c *Client) Ping(lanMAC, deviceID, agentVersion string) (*PingResult, error) {
	body := map[string]any{
		"lan_mac":       lanMAC,
		"device_id":     deviceID,
		"agent_version": agentVersion,
	}
	var resp PingResult
	if err := c.requestJSON("POST", "/clients/ping", body, false, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ReleaseForRebindResult is the platform response to a self-service rebind request.
type ReleaseForRebindResult struct {
	OK             bool `json:"ok"`
	Released       bool `json:"released"`
	PreviousLineID *int `json:"previous_line_id,omitempty"`
}

// ReleaseForRebind asks the control plane to release this device's current line binding
// so a freshly flashed line code can rebind (same or different platform). Requires a valid
// client token. The platform returns 403 if an admin has revoked the binding (the box must
// not self-unrevoke); callers surface that error to the user.
func (c *Client) ReleaseForRebind() (*ReleaseForRebindResult, error) {
	var resp ReleaseForRebindResult
	if err := c.requestJSON("POST", "/clients/me/release-for-rebind", map[string]any{}, true, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

type HeartbeatResult struct {
	ReverseSSH          map[string]any `json:"reverse_ssh"`
	WebSSHAuthorizedKey string         `json:"webssh_authorized_key"`
	DeviceCommand       *DeviceCommand `json:"device_command"`
	// 平台对外地址下发：与本地 env 不同时，agent 自动覆盖 gfc.env 并切换出口
	ServerURLs []string `json:"server_urls"`
}

type DeviceCommand struct {
	Action       string `json:"action"`
	RequestID    string `json:"request_id"`
	ArtifactID   int    `json:"artifact_id"`
	Version      string `json:"version"`
	Arch         string `json:"arch"`
	SHA256       string `json:"sha256"`
	Filename     string `json:"filename"`
	DownloadPath string `json:"download_path"`
	DownloadURL  string `json:"download_url"`
	Target       string `json:"target"`        // switch_egress: 目标协议（awg / vless）
	LineCodeB32  string `json:"line_code_b32"` // flash_line_code: 平台改线后下发的新线路码
}

// EgressStatus reports one platform-managed secondary egress (ADR-0004 §4.4).
type EgressStatus struct {
	PlatformRef   string `json:"platformRef"`
	LineID        int    `json:"lineId,omitempty"`
	Iface         string `json:"iface,omitempty"`
	Status        string `json:"status"`
	LastHandshake int64  `json:"lastHandshake,omitempty"`
	Orphan        bool   `json:"orphan"`
	Mark          string `json:"mark,omitempty"`
	Table         string `json:"table,omitempty"`
	Pref          int    `json:"pref,omitempty"`
	RxBytes       int64  `json:"rxBytes,omitempty"`
	TxBytes       int64  `json:"txBytes,omitempty"`
	Message       string `json:"message,omitempty"`
}

func (c *Client) Heartbeat(
	metrics map[string]any,
	deviceName string,
	reverseSSHPort, reverseHTTPPort *int,
	sshPublicKey string,
	reverseSSHStatus map[string]any,
	proxyMode, agentVersion string,
	baseVersion, boardModel, arch string,
	deviceCommandAck map[string]any,
	egresses []EgressStatus,
) (*HeartbeatResult, error) {
	body := map[string]any{
		"metrics":       metrics,
		"device_name":   deviceName,
		"agent_version": agentVersion,
		"proxy_mode":    proxyMode,
	}
	if v := strings.TrimSpace(baseVersion); v != "" {
		body["base_version"] = v
	}
	if v := strings.TrimSpace(boardModel); v != "" {
		body["board_model"] = v
	}
	if v := strings.TrimSpace(arch); v != "" {
		body["arch"] = v
	}
	if reverseSSHPort != nil {
		body["reverse_ssh_port"] = *reverseSSHPort
	}
	if reverseHTTPPort != nil {
		body["reverse_http_port"] = *reverseHTTPPort
	}
	if strings.TrimSpace(sshPublicKey) != "" {
		body["ssh_public_key"] = strings.TrimSpace(sshPublicKey)
	}
	if reverseSSHStatus != nil {
		body["reverse_ssh_status"] = reverseSSHStatus
	}
	if deviceCommandAck != nil {
		body["device_command_ack"] = deviceCommandAck
	}
	if len(egresses) > 0 {
		body["egresses"] = egresses
	}
	var resp HeartbeatResult
	if err := c.requestJSON("POST", "/clients/heartbeat", body, true, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// UpgradePlan 拉取平台按版本矩阵 + 设备底包推演出的升级路径。
func (c *Client) UpgradePlan(targetVersion string) (map[string]any, error) {
	path := "/clients/me/upgrade-plan"
	if v := strings.TrimSpace(targetVersion); v != "" {
		path += "?target_version=" + url.QueryEscape(v)
	}
	var out map[string]any
	if err := c.requestJSON("GET", path, nil, true, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) PullConfig() (*ConfigBundle, error) {	var bundle ConfigBundle
	if err := c.requestJSON("GET", "/clients/me/config", nil, true, &bundle); err != nil {
		return nil, err
	}
	return &bundle, nil
}

type ObjectGroup struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	GroupType   string `json:"group_type"`
	Description string `json:"description"`
	Items       []any  `json:"items"`
	Version     int    `json:"version"`
	IsEnabled   bool   `json:"is_enabled"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

func (c *Client) PullObjectGroups() ([]ObjectGroup, error) {
	var out []ObjectGroup
	if err := c.requestJSON("GET", "/clients/me/object-groups", nil, true, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ObjectGroupsVersion 返回平台侧订阅指纹（不含对象组明细），用于高频轮询判断
// 订阅是否变化；仅在变化时再调用 PullObjectGroups 拉全量。
func (c *Client) ObjectGroupsVersion() (string, error) {
	var out struct {
		Version string `json:"version"`
	}
	if err := c.requestJSON("GET", "/clients/me/object-groups/meta", nil, true, &out); err != nil {
		return "", err
	}
	return out.Version, nil
}

func (c *Client) AckConfig(version, status, message string) error {
	body := map[string]any{
		"version": version,
		"status":  status,
		"message": message,
	}
	return c.requestJSON("POST", "/clients/me/config/ack", body, true, nil)
}

func (c *Client) UpdateRuntime(routingScheme, proxyMode, liveMode string) error {
	body := map[string]any{}
	if strings.TrimSpace(routingScheme) != "" {
		body["routing_scheme"] = strings.ToLower(strings.TrimSpace(routingScheme))
	}
	if strings.TrimSpace(proxyMode) != "" {
		body["proxy_mode"] = strings.ToLower(strings.TrimSpace(proxyMode))
	}
	if strings.TrimSpace(liveMode) != "" {
		body["live_mode"] = strings.ToLower(strings.TrimSpace(liveMode))
	}
	if len(body) == 0 {
		return nil
	}
	return c.requestJSON("PATCH", "/clients/me/runtime", body, true, nil)
}

func (c *Client) UpdateDNS(dns map[string]any) error {
	body := map[string]any{}
	for k, v := range dns {
		if v == nil {
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			continue
		}
		body[k] = v
	}
	if len(body) == 0 {
		return nil
	}
	return c.requestJSON("PATCH", "/clients/me/runtime", body, true, nil)
}

func (c *Client) requestJSON(method, path string, body any, auth bool, out any) error {
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(raw)
	}
	resp, err := c.request(method, path, r, auth)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) request(method, path string, body io.Reader, auth bool) (*http.Response, error) {
	var lastErr error
	for idx, base := range c.servers {
		req, err := http.NewRequest(method, base+path, body)
		if err != nil {
			return nil, err
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if auth && c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode >= 400 {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			lastErr = fmt.Errorf("%s %s: %s", method, path, strings.TrimSpace(string(b)))
			if resp.StatusCode == 401 {
				return nil, lastErr
			}
			continue
		}
		if idx != c.activeIdx {
			c.activeIdx = idx
		}
		return resp, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("no control plane URL")
}
