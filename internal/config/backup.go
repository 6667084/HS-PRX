package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	BackupFormat  = "hs-prx-backup"
	BackupVersion = 1

	BackupScopeAll   = "all"
	BackupScopeNodes = "nodes"

	ImportModeMerge   = "merge"
	ImportModeReplace = "replace"
)

// BackupEnvelope is the canonical portable JSON format for exporting and importing
// either the entire HS-PRX configuration or only nodes & groups when migrating devices.
type BackupEnvelope struct {
	Format     string      `json:"format"`
	Version    int         `json:"version"`
	Scope      string      `json:"scope"` // "all" | "nodes"
	ExportedAt time.Time   `json:"exported_at"`
	AppVersion string      `json:"app_version,omitempty"`
	Config     *Config     `json:"config,omitempty"`
	Groups     []NodeGroup `json:"groups,omitempty"`
	Nodes      []Node      `json:"nodes,omitempty"`
	URIs       []string    `json:"uris,omitempty"`
}

// ImportSummary describes the outcome of a config or nodes backup import.
type ImportSummary struct {
	Scope             string `json:"scope"`
	Mode              string `json:"mode"`
	ImportedGroups    int    `json:"imported_groups"`
	ImportedNodes     int    `json:"imported_nodes"`
	SkippedDuplicates int    `json:"skipped_duplicates"`
	ImportedEndpoints int    `json:"imported_endpoints"`
	TotalGroups       int    `json:"total_groups"`
	TotalNodes        int    `json:"total_nodes"`
	TotalEndpoints    int    `json:"total_endpoints"`
}

// ExportFullBackup exports a complete portable backup containing all groups, nodes (with passwords),
// proxy endpoints (with auth passwords), routing rules, DNS, health, alerts, updates, and desktop preferences.
// Host-specific API tokens, Web passwords, and local binary paths are cleared for safe cross-machine migration.
func ExportFullBackup(cfg Config, appVersion string) BackupEnvelope {
	cp := cfg.Clone()
	cp.Normalize()
	cp.API.Token = ""
	cp.API.WebPassword = ""
	cp.API.WebPasswordHash = ""
	cp.API.PublicHosts = nil
	cp.Updates.CoreBinaryPath = ""
	return BackupEnvelope{
		Format:     BackupFormat,
		Version:    BackupVersion,
		Scope:      BackupScopeAll,
		ExportedAt: time.Now(),
		AppVersion: strings.TrimSpace(appVersion),
		Config:     &cp,
	}
}

// ExportNodesBackup exports all node groups and full node configurations (with passwords and country codes)
// along with canonical anytls:// share links for easy one-click migration.
func ExportNodesBackup(cfg Config, appVersion string) BackupEnvelope {
	cp := cfg.Clone()
	cp.Normalize()
	uris := make([]string, 0, len(cp.Nodes))
	for _, n := range cp.Nodes {
		uris = append(uris, FormatAnyTLSURI(n))
	}
	return BackupEnvelope{
		Format:     BackupFormat,
		Version:    BackupVersion,
		Scope:      BackupScopeNodes,
		ExportedAt: time.Now(),
		AppVersion: strings.TrimSpace(appVersion),
		Groups:     cp.Groups,
		Nodes:      cp.Nodes,
		URIs:       uris,
	}
}

// ExportNodesURIs returns all configured nodes formatted as newline-separated anytls:// share links.
func ExportNodesURIs(cfg Config) string {
	cp := cfg.Clone()
	cp.Normalize()
	lines := make([]string, 0, len(cp.Nodes))
	for _, n := range cp.Nodes {
		lines = append(lines, FormatAnyTLSURI(n))
	}
	return strings.Join(lines, "\n")
}

// ApplyBackupImport validates and applies an imported backup (full config or nodes-only) onto cur.
// It preserves target-host API credentials/listen address and local core_binary_path so migrating
// from another machine never breaks local access.
func ApplyBackupImport(cur Config, scope, mode string, raw []byte, isExternalWeb bool) (Config, ImportSummary, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	if scope == "" {
		scope = BackupScopeAll
	}
	if scope != BackupScopeAll && scope != BackupScopeNodes {
		return Config{}, ImportSummary{}, fmt.Errorf("不支持的导入范围 %q（仅支持 all 或 nodes）", scope)
	}

	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		if scope == BackupScopeAll {
			mode = ImportModeReplace
		} else {
			mode = ImportModeMerge
		}
	}
	if mode != ImportModeMerge && mode != ImportModeReplace {
		return Config{}, ImportSummary{}, fmt.Errorf("不支持的导入模式 %q（仅支持 merge 或 replace）", mode)
	}

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Config{}, ImportSummary{}, errors.New("导入内容不能为空")
	}

	if scope == BackupScopeAll {
		if mode != ImportModeReplace {
			return Config{}, ImportSummary{}, errors.New("完整配置导入仅支持 replace 覆盖模式（如需合并节点请使用「导入节点」）")
		}
		return importFullConfig(cur, trimmed, isExternalWeb)
	}
	return importNodesOnly(cur, mode, trimmed)
}

// ValidateFullConfigJSON verifies that raw JSON represents a genuine complete HS-PRX config object
// (non-null object with at least 2 valid non-null core sections, and explicit array types for nodes/endpoints when present)
// so truncated or malformed payloads like {"config":{}} or {"routing":null,"dns":null} can never wipe existing nodes/ports.
func ValidateFullConfigJSON(raw []byte) error {
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err != nil || rawMap == nil {
		return errors.New("完整配置必须是非空的 JSON 对象")
	}
	coreObjectKeys := []string{"routing", "dns", "health", "alerts", "updates", "api", "desktop"}
	coreArrayKeys := []string{"endpoints", "nodes", "groups"}
	nonNullCore := 0
	for _, k := range coreObjectKeys {
		v, ok := rawMap[k]
		if !ok {
			continue
		}
		t := bytes.TrimSpace(v)
		if len(t) == 0 || bytes.Equal(t, []byte("null")) {
			return fmt.Errorf("完整配置字段 %q 不能为 null", k)
		}
		if t[0] != '{' {
			return fmt.Errorf("完整配置字段 %q 必须是 JSON 对象", k)
		}
		nonNullCore++
	}
	for _, k := range coreArrayKeys {
		v, ok := rawMap[k]
		if !ok {
			continue
		}
		t := bytes.TrimSpace(v)
		if len(t) == 0 || bytes.Equal(t, []byte("null")) {
			// Accept null for nodes/groups only when explicit full backup? No: require explicit array [] to clear!
			return fmt.Errorf("完整配置字段 %q 不能为 null（如需清空请显式传 []）", k)
		}
		if t[0] != '[' {
			return fmt.Errorf("完整配置字段 %q 必须是 JSON 数组", k)
		}
		nonNullCore++
	}
	if nonNullCore < 2 {
		return errors.New("未识别到有效的 HS-PRX 完整配置文件（至少需包含两项非空核心配置段）")
	}
	return nil
}

func importFullConfig(cur Config, trimmed []byte, isExternalWeb bool) (Config, ImportSummary, error) {
	var envRaw struct {
		Format string          `json:"format"`
		Scope  string          `json:"scope"`
		Config json.RawMessage `json:"config"`
	}
	var incoming Config
	parsed := false

	if err := json.Unmarshal(trimmed, &envRaw); err == nil && (envRaw.Format != "" || envRaw.Scope != "" || len(bytes.TrimSpace(envRaw.Config)) > 0) {
		if envRaw.Format != "" && envRaw.Format != BackupFormat {
			return Config{}, ImportSummary{}, fmt.Errorf("不支持的备份文件格式 %q", envRaw.Format)
		}
		if envRaw.Scope == BackupScopeNodes && len(bytes.TrimSpace(envRaw.Config)) == 0 {
			return Config{}, ImportSummary{}, errors.New("该备份文件仅包含节点信息，请点击「导入节点」进行导入")
		}
		if envRaw.Scope != "" && envRaw.Scope != BackupScopeAll {
			return Config{}, ImportSummary{}, fmt.Errorf("该备份文件范围为 %q，无法用于完整配置导入", envRaw.Scope)
		}
		cfgBytes := bytes.TrimSpace(envRaw.Config)
		if len(cfgBytes) == 0 || bytes.Equal(cfgBytes, []byte("null")) {
			return Config{}, ImportSummary{}, errors.New("备份文件中缺少完整的 config 配置字段")
		}
		if err := ValidateFullConfigJSON(cfgBytes); err != nil {
			return Config{}, ImportSummary{}, fmt.Errorf("备份 config 字段无效：%w", err)
		}
		decoded, decErr := DecodeConfigBytes(cfgBytes)
		if decErr != nil {
			return Config{}, ImportSummary{}, fmt.Errorf("解析备份 config 字段失败：%w", decErr)
		}
		incoming = decoded
		parsed = true
	}

	if !parsed {
		// Also accept a raw HS-PRX config.json file directly for convenient migration.
		if err := ValidateFullConfigJSON(trimmed); err != nil {
			return Config{}, ImportSummary{}, err
		}
		decoded, decErr := DecodeConfigBytes(trimmed)
		if decErr != nil {
			return Config{}, ImportSummary{}, fmt.Errorf("解析配置 JSON 失败：%w", decErr)
		}
		incoming = decoded
	}

	// Reject redacted node backups where passwords were stripped.
	for _, n := range incoming.Nodes {
		if strings.TrimSpace(n.Password) == "" {
			return Config{}, ImportSummary{}, fmt.Errorf("节点 %q 缺少密码（请使用「导出全部配置」生成的完整备份文件）", n.Name)
		}
	}

	// Preserve target machine's API binding/credentials & local core binary path.
	incoming.API = cur.API
	incoming.Updates.CoreBinaryPath = cur.Updates.CoreBinaryPath
	if isExternalWeb {
		incoming.Desktop = cur.Desktop
		incoming.Alerts.DesktopNotify = cur.Alerts.DesktopNotify
		incoming.Alerts.CriticalPopup = cur.Alerts.CriticalPopup
		incoming.Alerts.NotifyEvents = cur.Alerts.NotifyEvents
	}

	incoming.Normalize()
	if err := incoming.Validate(); err != nil {
		return Config{}, ImportSummary{}, fmt.Errorf("配置校验未通过：%w", err)
	}

	sum := ImportSummary{
		Scope:             BackupScopeAll,
		Mode:              ImportModeReplace,
		ImportedGroups:    len(incoming.Groups),
		ImportedNodes:     len(incoming.Nodes),
		ImportedEndpoints: len(incoming.Endpoints),
		TotalGroups:       len(incoming.Groups),
		TotalNodes:        len(incoming.Nodes),
		TotalEndpoints:    len(incoming.Endpoints),
	}
	return incoming, sum, nil
}

func importNodesOnly(cur Config, mode string, trimmed []byte) (Config, ImportSummary, error) {
	inGroups, inNodes, err := parseNodesPayload(trimmed)
	if err != nil {
		return Config{}, ImportSummary{}, err
	}
	if len(inNodes) == 0 {
		return Config{}, ImportSummary{}, errors.New("导入内容中未包含任何节点")
	}

	for i := range inNodes {
		inNodes[i].ID = strings.TrimSpace(inNodes[i].ID)
		if inNodes[i].ID == "" {
			inNodes[i].ID = NewID("node")
		}
		inNodes[i].Server = strings.TrimSpace(inNodes[i].Server)
		inNodes[i].SNI = strings.TrimSpace(inNodes[i].SNI)
		inNodes[i].Name = strings.TrimSpace(inNodes[i].Name)
		if inNodes[i].Port == 0 {
			inNodes[i].Port = 443
		}
		if inNodes[i].Name == "" {
			inNodes[i].Name = fmt.Sprintf("%s:%d", inNodes[i].Server, inNodes[i].Port)
		}
		if inNodes[i].Server == "" {
			return Config{}, ImportSummary{}, fmt.Errorf("第 %d 个节点缺少服务器地址", i+1)
		}
		if inNodes[i].Password == "" {
			return Config{}, ImportSummary{}, fmt.Errorf("节点 %q 缺少密码（请使用「导出节点」生成的完整备份文件或 anytls:// 链接）", inNodes[i].Name)
		}
	}

	next := cur.Clone()
	next.Normalize()

	sum := ImportSummary{
		Scope: BackupScopeNodes,
		Mode:  mode,
	}

	if mode == ImportModeReplace {
		// Replace nodes cleanly; reconcile groups and endpoint bindings so Validate() never fails on dangling refs.
		validGroups := make(map[string]struct{}, len(next.Groups))
		if len(inGroups) > 0 {
			next.Groups = make([]NodeGroup, 0, len(inGroups))
			seenGrpID := map[string]struct{}{}
			seenGrpName := map[string]struct{}{}
			for _, g := range inGroups {
				g.ID = strings.TrimSpace(g.ID)
				g.Name = strings.TrimSpace(g.Name)
				if g.ID == "" {
					g.ID = NewID("grp")
				}
				if g.Name == "" {
					continue
				}
				lk := strings.ToLower(g.Name)
				if _, dup := seenGrpID[g.ID]; dup {
					continue
				}
				if _, dup := seenGrpName[lk]; dup {
					continue
				}
				seenGrpID[g.ID] = struct{}{}
				seenGrpName[lk] = struct{}{}
				validGroups[g.ID] = struct{}{}
				next.Groups = append(next.Groups, g)
			}
			sum.ImportedGroups = len(next.Groups)
		} else {
			for _, g := range next.Groups {
				validGroups[g.ID] = struct{}{}
			}
		}

		seenNodeID := map[string]struct{}{}
		replacedNodes := make([]Node, 0, len(inNodes))
		for _, n := range inNodes {
			if _, dup := seenNodeID[n.ID]; dup {
				n.ID = NewID("node")
			}
			if n.GroupID != "" {
				if _, ok := validGroups[n.GroupID]; !ok {
					n.GroupID = ""
				}
			}
			seenNodeID[n.ID] = struct{}{}
			replacedNodes = append(replacedNodes, n)
		}
		next.Nodes = replacedNodes

		// Reconcile endpoint references against the replaced node & group sets.
		for i := range next.Endpoints {
			if next.Endpoints[i].GroupID != "" {
				if _, ok := validGroups[next.Endpoints[i].GroupID]; !ok {
					next.Endpoints[i].GroupID = ""
				}
			}
			if len(next.Endpoints[i].NodeIDs) > 0 {
				kept := make([]string, 0, len(next.Endpoints[i].NodeIDs))
				for _, nid := range next.Endpoints[i].NodeIDs {
					if _, ok := seenNodeID[nid]; ok {
						kept = append(kept, nid)
					}
				}
				next.Endpoints[i].NodeIDs = kept
			}
		}

		next.Normalize()
		if err := next.Validate(); err != nil {
			return Config{}, ImportSummary{}, fmt.Errorf("节点配置校验未通过：%w", err)
		}
		sum.ImportedNodes = len(next.Nodes)
		sum.TotalGroups = len(next.Groups)
		sum.TotalNodes = len(next.Nodes)
		sum.TotalEndpoints = len(next.Endpoints)
		return next, sum, nil
	}

	// Merge mode: preserve all existing groups, nodes, and endpoints; map/add incoming groups and deduplicate nodes.
	groupByID := make(map[string]string, len(next.Groups))
	groupByName := make(map[string]string, len(next.Groups))
	for _, g := range next.Groups {
		groupByID[g.ID] = g.ID
		groupByName[strings.ToLower(g.Name)] = g.ID
	}

	incomingGroupMap := map[string]string{}
	for _, g := range inGroups {
		origID := strings.TrimSpace(g.ID)
		name := strings.TrimSpace(g.Name)
		if name == "" {
			continue
		}
		if existingID, ok := groupByName[strings.ToLower(name)]; ok {
			if origID != "" {
				incomingGroupMap[origID] = existingID
			}
			continue
		}
		newID := origID
		if newID == "" {
			newID = NewID("grp")
		} else if _, exists := groupByID[newID]; exists {
			newID = NewID("grp")
		}
		next.Groups = append(next.Groups, NodeGroup{ID: newID, Name: name, Strategy: g.Strategy})
		groupByID[newID] = newID
		groupByName[strings.ToLower(name)] = newID
		if origID != "" {
			incomingGroupMap[origID] = newID
		}
		sum.ImportedGroups++
	}

	existingNodeIDs := make(map[string]struct{}, len(next.Nodes))
	existingNodeKeys := make(map[string]struct{}, len(next.Nodes))
	for _, n := range next.Nodes {
		existingNodeIDs[n.ID] = struct{}{}
		existingNodeKeys[nodeDedupeKey(n)] = struct{}{}
	}

	for _, n := range inNodes {
		key := nodeDedupeKey(n)
		if _, dup := existingNodeKeys[key]; dup {
			sum.SkippedDuplicates++
			continue
		}
		if n.GroupID != "" {
			if mapped, ok := incomingGroupMap[n.GroupID]; ok {
				n.GroupID = mapped
			} else if _, ok := groupByID[n.GroupID]; !ok {
				n.GroupID = ""
			}
		}
		if _, dupID := existingNodeIDs[n.ID]; dupID {
			n.ID = NewID("node")
		}
		existingNodeIDs[n.ID] = struct{}{}
		existingNodeKeys[key] = struct{}{}
		next.Nodes = append(next.Nodes, n)
		sum.ImportedNodes++
	}

	next.Normalize()
	if err := next.Validate(); err != nil {
		return Config{}, ImportSummary{}, fmt.Errorf("节点配置校验未通过：%w", err)
	}
	sum.TotalGroups = len(next.Groups)
	sum.TotalNodes = len(next.Nodes)
	sum.TotalEndpoints = len(next.Endpoints)
	return next, sum, nil
}

func nodeDedupeKey(n Node) string {
	return strings.ToLower(strings.TrimSpace(n.Server)) + "|" +
		fmt.Sprintf("%d", n.Port) + "|" +
		n.Password + "|" +
		strings.ToLower(strings.TrimSpace(n.SNI)) + "|" +
		strings.ToLower(strings.Join(n.ALPN, ",")) + "|" +
		strings.ToLower(strings.TrimSpace(n.Fingerprint)) + "|" +
		fmt.Sprintf("%t", n.Insecure)
}

func parseNodesPayload(trimmed []byte) ([]NodeGroup, []Node, error) {
	if trimmed[0] == '{' {
		var env BackupEnvelope
		if err := json.Unmarshal(trimmed, &env); err == nil {
			if len(env.Nodes) > 0 {
				return env.Groups, env.Nodes, nil
			}
			if env.Config != nil && len(env.Config.Nodes) > 0 {
				return env.Config.Groups, env.Config.Nodes, nil
			}
			if len(env.URIs) > 0 {
				nodes, perr := ParseNodesInput(strings.Join(env.URIs, "\n"))
				if perr != nil {
					return nil, nil, perr
				}
				return env.Groups, nodes, nil
			}
		}
		var cfg Config
		if err := json.Unmarshal(trimmed, &cfg); err == nil && len(cfg.Nodes) > 0 {
			return cfg.Groups, cfg.Nodes, nil
		}
		return nil, nil, errors.New("JSON 文件中未找到有效的节点列表")
	}

	if trimmed[0] == '[' {
		var nodes []Node
		if err := json.Unmarshal(trimmed, &nodes); err == nil {
			for i := range nodes {
				if !nodes[i].Enabled && nodes[i].ID == "" {
					nodes[i].Enabled = true
				}
			}
			return nil, nodes, nil
		}
		return nil, nil, errors.New("无法解析节点 JSON 数组")
	}

	// Fallback: plain anytls:// links, Base64 subscription, or Clash AnyTLS YAML.
	nodes, err := ParseNodesInput(string(trimmed))
	if err != nil {
		return nil, nil, err
	}
	return nil, nodes, nil
}
