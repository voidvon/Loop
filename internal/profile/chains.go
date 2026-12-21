package profile

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const ChainsFileName = "chains.json"

// ProxyChain configures a two-hop proxy chain where traffic targeting Exit is
// dialled through Relay via sing-box outbound detour.
type ProxyChain struct {
	ID    string `json:"id"`
	Relay string `json:"relay"`
	Exit  string `json:"exit"`
}

type ChainList struct {
	Chains []ProxyChain `json:"chains"`
}

func isNodeKey(key string) bool {
	if !strings.HasPrefix(key, "node-") || len(key) != 37 {
		return false
	}
	_, err := hex.DecodeString(strings.TrimPrefix(key, "node-"))
	return err == nil
}

// ValidateChains enforces structural integrity and the two-hop invariant:
// every exit node maps to at most one relay, no self-loops, and no chaining
// across multiple hops (which also prevents all detour cycles).
func ValidateChains(chains []ProxyChain) error {
	ids := map[string]bool{}
	relays := map[string]bool{}
	exits := map[string]bool{}
	for _, chain := range chains {
		if strings.TrimSpace(chain.ID) == "" || ids[chain.ID] {
			return errors.New("链式代理 ID 无效或重复")
		}
		ids[chain.ID] = true
		if !isNodeKey(chain.Relay) {
			return fmt.Errorf("中转节点标识无效：%s", chain.Relay)
		}
		if !isNodeKey(chain.Exit) {
			return fmt.Errorf("出口节点标识无效：%s", chain.Exit)
		}
		if chain.Relay == chain.Exit {
			return errors.New("中转节点和出口节点不能相同")
		}
		if exits[chain.Exit] {
			return errors.New("同一出口节点只能配置一条链式代理")
		}
		exits[chain.Exit] = true
		relays[chain.Relay] = true
	}
	for key := range exits {
		if relays[key] {
			return errors.New("当前仅支持两跳链式代理，节点不能同时作为中转节点和出口节点")
		}
	}
	return nil
}

func (s Store) Chains() ([]ProxyChain, error) {
	var list ChainList
	err := readJSON(filepath.Join(s.Dir, ChainsFileName), &list)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := ValidateChains(list.Chains); err != nil {
		return nil, err
	}
	return list.Chains, nil
}

func (s Store) ChainByExit() (map[string]ProxyChain, error) {
	chains, err := s.Chains()
	if err != nil {
		return nil, err
	}
	byExit := make(map[string]ProxyChain, len(chains))
	for _, chain := range chains {
		byExit[chain.Exit] = chain
	}
	return byExit, nil
}

func (s Store) SaveChain(chain ProxyChain) (ProxyChain, error) {
	sources, err := s.Sources()
	if err != nil {
		return ProxyChain{}, err
	}
	existingNodes := map[string]bool{}
	for _, source := range sources {
		for _, node := range source.Nodes {
			existingNodes[NodeKey(source.ID, node.ID)] = true
		}
	}
	if !existingNodes[chain.Relay] {
		return ProxyChain{}, errors.New("所选中转节点不存在或已失效，请重新选择")
	}
	if !existingNodes[chain.Exit] {
		return ProxyChain{}, errors.New("所选出口节点不存在或已失效，请重新选择")
	}
	chains, err := s.Chains()
	if err != nil {
		return ProxyChain{}, err
	}
	if strings.TrimSpace(chain.ID) == "" {
		chain.ID = NewID()
	}
	replaced := false
	for i := range chains {
		if chains[i].ID == chain.ID {
			chains[i] = chain
			replaced = true
			break
		}
	}
	if !replaced {
		chains = append(chains, chain)
	}
	if err := ValidateChains(chains); err != nil {
		return ProxyChain{}, err
	}
	if err := WriteJSON(filepath.Join(s.Dir, ChainsFileName), ChainList{Chains: chains}); err != nil {
		return ProxyChain{}, err
	}
	return chain, nil
}

func (s Store) DeleteChain(id string) error {
	chains, err := s.Chains()
	if err != nil {
		return err
	}
	for i, chain := range chains {
		if chain.ID == id {
			chains = append(chains[:i], chains[i+1:]...)
			return WriteJSON(filepath.Join(s.Dir, ChainsFileName), ChainList{Chains: chains})
		}
	}
	return errors.New("找不到要删除的链式代理")
}

// RestoreChains restores chains.json to an earlier snapshot during rollback.
func (s Store) RestoreChains(previous []byte, existed bool) error {
	path := filepath.Join(s.Dir, ChainsFileName)
	if !existed {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return writePrivateFile(path, previous)
}

// ReadChainsRaw returns the raw chains.json bytes and whether the file existed.
func (s Store) ReadChainsRaw() ([]byte, bool, error) {
	path := filepath.Join(s.Dir, ChainsFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// CompileChainPair builds a minimal sing-box config with relay and exit nodes
// wired together via detour so sing-box check can validate compatibility even
// when no active routing session is running.
func (s Store) CompileChainPair(relayKey, exitKey string) (map[string]any, error) {
	sources, err := s.Sources()
	if err != nil {
		return nil, err
	}
	var relayNode, exitNode *Node
	for _, source := range sources {
		for i := range source.Nodes {
			key := NodeKey(source.ID, source.Nodes[i].ID)
			if key == relayKey {
				n := source.Nodes[i]
				relayNode = &n
			}
			if key == exitKey {
				n := source.Nodes[i]
				exitNode = &n
			}
		}
	}
	if relayNode == nil {
		return nil, errors.New("找不到中转节点")
	}
	if exitNode == nil {
		return nil, errors.New("找不到出口节点")
	}
	config, err := s.compileNode(exitNode)
	if err != nil {
		return nil, err
	}
	outbounds := config["outbounds"].([]any)
	// First outbound is exitNode tagged "proxy".
	exitOut := outbounds[0].(map[string]any)
	relayOut := cloneOutbound(relayNode.Outbound)
	relayOut["tag"] = "chain-relay-check"
	delete(relayOut, "domain_resolver")
	applyDetour(exitOut, "chain-relay-check")
	config["outbounds"] = append([]any{relayOut}, outbounds...)
	return config, nil
}

// applyDetour configures an outbound to dial through relayTag, removing dial
// fields that sing-box forbids combining with detour.
func applyDetour(outbound map[string]any, relayTag string) {
	outbound["detour"] = relayTag
	for _, key := range []string{
		"bind_interface", "inet4_bind_address", "inet6_bind_address",
		"routing_mark", "reuse_addr", "netns", "connect_timeout",
		"tcp_fast_open", "tcp_multi_path", "udp_fragment", "domain_resolver",
	} {
		delete(outbound, key)
	}
}
