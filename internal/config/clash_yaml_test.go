package config

import (
	"slices"
	"testing"
)

func TestParseClashBlockListALPNKeepsFollowingKeys(t *testing.T) {
	nodes, err := ParseNodesInput(`proxies:
  - name: 示例
    type: anytls
    server: node.example.com
    port: 443
    password: "placeholder-node-pass"
    alpn:
      - h2
      - "http/1.1"
    sni: tls.example.com
    client-fingerprint: chrome
  - name: 第二个
    type: anytls
    server: node2.example.com
    port: 8443
    password: placeholder-node-pass
    alpn:
    - h2
proxy-groups:
  - name: 选择
    type: select
    proxies:
      - 示例`)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 {
		t.Fatalf("imported %d nodes, want 2: %+v", len(nodes), nodes)
	}
	first := nodes[0]
	if first.Name != "示例" || !slices.Equal(first.ALPN, []string{"h2", "http/1.1"}) ||
		first.SNI != "tls.example.com" || first.Fingerprint != "chrome" {
		t.Fatalf("first node parsed wrong: ALPN=%v SNI=%q fp=%q", first.ALPN, first.SNI, first.Fingerprint)
	}
	second := nodes[1]
	if second.Name != "第二个" || second.Port != 8443 || !slices.Equal(second.ALPN, []string{"h2"}) {
		t.Fatalf("second node (compact list) parsed wrong: %+v", second)
	}
}

func TestParseClashNodeBoundariesFollowIndentation(t *testing.T) {
	// A fragment copied from an indented file: the first line lost its indentation, nested
	// options must not leak into node fields, and alpn may be the last key of a node.
	nodes, err := ParseNodesInput(`- name: A
    type: anytls
    server: a.example.com
    password: placeholder-node-pass
    smux:
      enabled: true
      sni: nested.example.com
    sni: a.example.com
    alpn:
      - h2
  - {name: B, type: anytls, server: b.example.com, port: 443, password: placeholder-node-pass, alpn: [h2, http/1.1]}
  - name: C
    type: anytls
    server: c.example.com
    password: placeholder-node-pass`)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 3 {
		t.Fatalf("imported %d nodes, want 3: %+v", len(nodes), nodes)
	}
	if nodes[0].SNI != "a.example.com" || !slices.Equal(nodes[0].ALPN, []string{"h2"}) {
		t.Fatalf("node A parsed wrong: SNI=%q ALPN=%v", nodes[0].SNI, nodes[0].ALPN)
	}
	if nodes[1].Name != "B" || !slices.Equal(nodes[1].ALPN, []string{"h2", "http/1.1"}) {
		t.Fatalf("inline node B parsed wrong: %+v", nodes[1])
	}
	if nodes[2].Name != "C" || nodes[2].Server != "c.example.com" {
		t.Fatalf("node C parsed wrong: %+v", nodes[2])
	}
}

func TestParseClashIgnoresEndOfLineComments(t *testing.T) {
	nodes, err := ParseNodesInput(`proxies:   # 节点列表
  - name: "Bob's #1"   # 名称里的 # 在引号内
    type: anytls # 协议
    server: node.example.com
    port: 443  # 端口
    password: "placeholder # 不是注释"
    alpn:  # 多行列表
      - h2   # 首选
      - 'http/1.1' # 备选
    sni: tls.example.com#frag
  - {name: Inline, type: anytls, server: inline.example.com, port: 443, password: placeholder-node-pass} # 行内节点`)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 {
		t.Fatalf("imported %d nodes, want 2: %+v", len(nodes), nodes)
	}
	n := nodes[0]
	if n.Name != "Bob's #1" || n.Port != 443 || n.Password != "placeholder # 不是注释" {
		t.Fatalf("quoted values / comments parsed wrong: name=%q port=%d password=%q", n.Name, n.Port, n.Password)
	}
	if !slices.Equal(n.ALPN, []string{"h2", "http/1.1"}) {
		t.Fatalf("ALPN = %v, want [h2 http/1.1]", n.ALPN)
	}
	// "#" not preceded by whitespace is part of the value (YAML comments need a space before #).
	if n.SNI != "tls.example.com#frag" {
		t.Fatalf("SNI = %q", n.SNI)
	}
	if nodes[1].Name != "Inline" || nodes[1].Server != "inline.example.com" {
		t.Fatalf("inline node with a trailing comment parsed wrong: %+v", nodes[1])
	}
	if got := stripYAMLComment("name: Bob's node # 注释"); got != "name: Bob's node " {
		t.Fatalf("apostrophe inside a plain scalar must not hide the comment: %q", got)
	}
}

func TestParseClashQuotedScalarsWithEscapes(t *testing.T) {
	nodes, err := ParseNodesInput(`proxies:
  - name: 'It''s # one'   # single-quoted: doubled quote, # inside
    type: anytls
    server: node.example.com
    port: 443
    password: "part\" # still password"  # escaped quote does not end the scalar
    sni: "tls.example.com"`)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 {
		t.Fatalf("imported %d nodes, want 1: %+v", len(nodes), nodes)
	}
	n := nodes[0]
	if n.Name != "It's # one" {
		t.Fatalf("name = %q", n.Name)
	}
	if n.Password != `part" # still password` {
		t.Fatalf("password = %q", n.Password)
	}
	if n.SNI != "tls.example.com" {
		t.Fatalf("sni = %q", n.SNI)
	}
}
