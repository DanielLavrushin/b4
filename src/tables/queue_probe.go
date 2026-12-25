package tables

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/daniellavrushin/b4/config"
)

var (
	queueProbeMu    sync.Mutex
	queueProbeCache = map[string]queueCaps{}
)

type queueCaps struct {
	probed      bool
	queue       bool
	ctPackets   bool
	ctDirection bool
	socketKey   string
	socketErr   error
	socketKmod  bool
	queueErr    error
}

func (c queueCaps) socketKmodLoadedSince() bool {
	return c.socketKey == "" && !c.socketKmod && kmodLoaded("nft_socket")
}

func (c queueCaps) lacksAnyOf(proven queueCaps) bool {
	return (proven.queue && !c.queue) || (proven.ctPackets && !c.ctPackets) || (proven.ctDirection && !c.ctDirection)
}

func nfqueueActionExpr(startNum, threads int) string {
	if threads > 1 {
		return fmt.Sprintf("queue num %d-%d bypass", startNum, startNum+threads-1)
	}
	return fmt.Sprintf("queue num %d bypass", startNum)
}

func probeQueueNft(queueAction string) queueCaps {
	loadKernelModules()

	queueProbeMu.Lock()
	defer queueProbeMu.Unlock()

	const probeTable = "_b4_queue_probe"
	_, _ = run("nft", "delete", "table", "inet", probeTable)
	if _, err := run("nft", "add", "table", "inet", probeTable); err != nil {
		return queueCaps{}
	}
	defer func() { _, _ = run("nft", "delete", "table", "inet", probeTable) }()
	if _, err := run("nft", "add", "chain", "inet", probeTable, "test"); err != nil {
		return queueCaps{}
	}

	caps := queueCaps{probed: true}

	queueRule := append([]string{"nft", "add", "rule", "inet", probeTable, "test", "counter"}, strings.Fields(queueAction)...)
	if out, err := run(queueRule...); err != nil {
		caps.queueErr = err
		kmodNoteRejected("nft_queue", "nft", out)
	} else {
		caps.queue = true
	}

	if out, err := run("nft", "add", "rule", "inet", probeTable, "test",
		"ct", "original", "packets", "<", "20", "counter", "accept"); err == nil {
		caps.ctPackets = true
	} else {
		kmodNoteRejected("nft_ct", "nft", out)
	}

	if out, err := run("nft", "add", "rule", "inet", probeTable, "test",
		"ct", "direction", "original", "counter", "accept"); err == nil {
		caps.ctDirection = true
	} else if caps.ctPackets {
		kmodNoteRejected("nft_ct", "nft", out)
	}

	caps.socketKmod = kmodLoaded("nft_socket")
	for _, key := range []string{"wildcard", "transparent"} {
		out, err := run("nft", "add", "rule", "inet", probeTable, "test", "socket", key, "0", "counter", "accept")
		if err == nil {
			caps.socketKey, caps.socketErr = key, nil
			break
		}
		caps.socketErr = err
		if key == "transparent" {
			kmodNoteRejected("nft_socket", "nft", out)
		}
	}

	return caps
}

func probeQueueNftCached(queueAction string) queueCaps {
	queueProbeMu.Lock()
	cached, ok := queueProbeCache[queueAction]
	queueProbeMu.Unlock()
	if ok && !cached.socketKmodLoadedSince() {
		return cached
	}

	caps := probeQueueNft(queueAction)
	if ok && (!caps.probed || caps.lacksAnyOf(cached)) {
		return cached
	}
	if !caps.probed {
		return caps
	}
	queueProbeMu.Lock()
	queueProbeCache[queueAction] = caps
	queueProbeMu.Unlock()
	return caps
}

func nfqueueMissingNft(cfg *config.Config) (missing []string, probed bool) {
	if !hasBinary("nft") {
		return nil, false
	}
	caps := probeQueueNft(nfqueueActionExpr(cfg.Queue.StartNum, cfg.Queue.Threads))
	if !caps.probed {
		return nil, false
	}
	if !caps.queue {
		missing = append(missing, "nft_queue")
	}
	if !caps.ctPackets {
		missing = append(missing, "nft_ct")
	}
	return missing, true
}

func nfqueueMissingIpt(legacy bool) (missing []string, probed bool) {
	loadKernelModules()

	ipt := iptCmdFor(false, legacy)
	if !hasBinary(ipt) {
		return nil, false
	}

	queueProbeMu.Lock()
	defer queueProbeMu.Unlock()

	const probeChain = "B4_QUEUE_PROBE"
	_, _ = run(ipt, "-w", "-t", "mangle", "-F", probeChain)
	_, _ = run(ipt, "-w", "-t", "mangle", "-X", probeChain)
	if _, err := run(ipt, "-w", "-t", "mangle", "-N", probeChain); err != nil {
		return nil, false
	}
	defer func() {
		_, _ = run(ipt, "-w", "-t", "mangle", "-F", probeChain)
		_, _ = run(ipt, "-w", "-t", "mangle", "-X", probeChain)
	}()

	if out, err := run(ipt, "-w", "-t", "mangle", "-A", probeChain,
		"-j", "NFQUEUE", "--queue-num", "0", "--queue-bypass"); err != nil {
		missing = append(missing, "xt_NFQUEUE")
		kmodNoteRejected("xt_NFQUEUE", ipt, out)
	}
	if out, err := run(ipt, "-w", "-t", "mangle", "-A", probeChain,
		"-p", "tcp", "-m", "connbytes", "--connbytes-dir", "original",
		"--connbytes-mode", "packets", "--connbytes", "0:10", "-j", "ACCEPT"); err != nil {
		missing = append(missing, "xt_connbytes")
		kmodNoteRejected("xt_connbytes", ipt, out)
	}
	return missing, true
}

func missingOnBackend(cfg *config.Config, nft func() ([]string, bool), ipt func(legacy bool) ([]string, bool)) (missing []string, probed bool) {
	backend := detectFirewallBackend(cfg)
	if backend == backendNFTables {
		return nft()
	}
	return ipt(backend == backendIPTablesLegacy)
}

func ProbeNFQueueCapability(cfg *config.Config) (available bool, missing []string, packages []string) {
	missing, probed := missingOnBackend(cfg, func() ([]string, bool) { return nfqueueMissingNft(cfg) }, nfqueueMissingIpt)
	return probed && !containsFatalQueueModule(missing), missing, kmodPkgsFor(missing)
}

func containsFatalQueueModule(missing []string) bool {
	for _, m := range missing {
		if m == "nft_queue" || m == "xt_NFQUEUE" {
			return true
		}
	}
	return false
}

const arkModule = "ark"

var nfqueueTakenFiles = []string{"/var/run/b4.nfqueue-taken", "/run/b4.nfqueue-taken"}

func NFQueueTakenBy() string {
	if kmodListedInProcModules(arkModule) {
		rememberNFQueueTaken(arkModule)
		return arkModule
	}
	return rememberedNFQueueTaken()
}

func ForgetNFQueueTaken() {
	for _, path := range nfqueueTakenFiles {
		_ = os.Remove(path)
	}
}

func rememberNFQueueTaken(name string) {
	if rememberedNFQueueTaken() == name {
		return
	}
	for _, path := range nfqueueTakenFiles {
		if os.WriteFile(path, []byte(name), 0o644) == nil {
			return
		}
	}
}

func rememberedNFQueueTaken() string {
	for _, path := range nfqueueTakenFiles {
		if data, err := os.ReadFile(path); err == nil {
			return strings.TrimSpace(string(data))
		}
	}
	return ""
}

func NFQueueInstances() []string {
	data, err := os.ReadFile(filepath.Join(kmodProcRoot, "net", "netfilter", "nfnetlink_queue"))
	if err != nil {
		return nil
	}
	var rows []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			rows = append(rows, strings.Join(f, " "))
		}
	}
	return rows
}
