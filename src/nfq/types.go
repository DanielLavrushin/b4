package nfq

import (
	"context"
	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sni"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/ctnl"
	"github.com/daniellavrushin/b4/dhcp"
	"github.com/daniellavrushin/b4/iphealth"
	"github.com/daniellavrushin/b4/sock"
	"github.com/daniellavrushin/b4/warmtuple"
	"github.com/florianl/go-nfqueue"
)

type Segment struct {
	Data  []byte
	Plain []byte
	Seq   uint32
}

type Pool struct {
	warmFlows          *warmtuple.Flows
	collectedBase      *config.Config
	collected          map[netip.Addr]collectedCandidate
	collectedMu        sync.RWMutex
	collectedPublished []string
	collectedPubBy     map[string]string
	collectedInstall   func(context.Context, *config.Config, func() bool) error
	collectedApplyMu   sync.Mutex
	collectedEpoch     atomic.Uint64
	collectedChanged   func(*sni.SuffixSet)
	collectedPaused    func() bool
	collectedCtx       context.Context
	collectedCancel    context.CancelFunc
	collectedDirty     bool
	collectedReinstall bool
	collectedQuiet     atomic.Bool
	collectedWasPaused atomic.Bool
	collectedEngineTUN bool
	collectedRetryAt   time.Time
	collectedRetryWait time.Duration
	collectedRefused   uint64
	collectedUnowned   uint64
	collectedFullNoted bool
	collectedPubGen    uint64
	collectedViewBase  *config.Config
	collectedViewGen   uint64
	collectedView      *config.Config
	Workers            []*Worker
	configMu           sync.Mutex
	Dhcp               *dhcp.Manager
	stopCleanup        chan struct{}
	cleanupDone        chan struct{}
	state              *runtimeState
	tunSrc             *tunSrcResolver
	tunSrcMissing      atomic.Bool
	dnsTCP             *dnsTCPServer
	dnsCopy            *dnsCopyListener
	conntrack          *ctnl.Worker
	dropSets           *dropSetWriter
}

type PacketInfo struct {
	IPHdrLen     int
	TCPHdrLen    int
	PayloadStart int
	PayloadLen   int
	Payload      []byte
	Seq0         uint32
	ID0          uint16
	IsIPv6       bool
}

type Worker struct {
	pool             *Pool
	warmFlows        *warmtuple.Flows
	packetsProcessed uint64
	lastOverflowLog  int64
	lastFakeSendLog  int64
	lastUDPFakeLog   int64
	lastOverlapLog   int64
	cfg              atomic.Value
	qnum             uint16
	ctx              context.Context
	cancel           context.CancelFunc
	q                *nfqueue.Nfqueue
	wg               sync.WaitGroup
	matcher          atomic.Value
	sock             *sock.Sender
	clientSock       *sock.Sender
	lookupSock       *sock.Sender
	telegramSock     *sock.Sender
	telegramFlows    *telegramFlows
	ipToMac          atomic.Value
	tlsCache         *tlsInfoCache
	wssize           *wsSizeCache
	wssizeGate       atomic.Pointer[streamGate]
	streams          *streamStartCache
	streamsGate      atomic.Pointer[streamGate]
	connTracker      *connStateTracker
	destState        *destStateTracker
	pendingHello     *pendingHelloCache
	hostHints        *hostHintCache
	quicFlows        *quicFlowCache
	voiceFlows       *voiceFlowCache
	udpTwins         *udpTwinCache
	direction        *queueDirectionState
	flowDrops        *flowDropPersistence
	ipHealth         *iphealth.Tracker
	pinHealth        *pinHealth
	pinAliases       *pinAliases
	goodIPs          *iphealth.KnownGood
	bans             *ipBans
	srcResolver      *tunSrcResolver
	tunLocalOnly     atomic.Bool
	holdStop         chan struct{}
	holdStopOnce     sync.Once
	holdsLive        atomic.Int32
	dnsCopy          *dnsCopyListener
	injector         *flowInjector
	onStep           func(step string, packet []byte)
	clock            func(d time.Duration)
	seed             int64
	quiet            bool
}
