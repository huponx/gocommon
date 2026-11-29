package grpcclient

import (
	"crypto/tls"
	"strings"
	"time"

	"github.com/huponx/gocommon/metrics"
	"github.com/huponx/gocommon/tlsconfig"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
)

type options struct {
	logger          *zap.Logger
	timeout         time.Duration
	insecure        bool
	tlsConfig       *tls.Config
	tlsErr          error
	block           bool
	maxRecvMsgSize  int
	maxSendMsgSize  int
	keepalive       keepalive.ClientParameters
	bearerToken     string
	bearerTokenFile string
	ctxToken        ctxToken
	metrics         *metrics.RPC
	extra           []grpc.DialOption
}

func defaultOptions() options {
	return options{
		logger:         zap.NewNop(),
		timeout:        5 * time.Second,
		insecure:       true,
		maxRecvMsgSize: 8 * 1024 * 1024,
		maxSendMsgSize: 8 * 1024 * 1024,
		keepalive: keepalive.ClientParameters{
			Time:                30 * time.Second,
			Timeout:             10 * time.Second,
			PermitWithoutStream: true,
		},
	}
}

type Option func(*options)

func WithLogger(log *zap.Logger) Option {
	return func(o *options) {
		if log != nil {
			o.logger = log
		}
	}
}

func WithTimeout(d time.Duration) Option {
	return func(o *options) {
		o.timeout = d
	}
}

func WithInsecure(insecure bool) Option {
	return func(o *options) {
		o.insecure = insecure
	}
}

func WithTLS(cfg *tls.Config) Option {
	return func(o *options) {
		o.tlsConfig = cfg
		o.insecure = false
	}
}

// WithTLSFiles turns TLS on and trusts the CA of cfg (plus the system roots); an empty cfg is the system roots only. A bad
// CA file is reported by Dial.
func WithTLSFiles(cfg tlsconfig.ClientConfig) Option {
	return func(o *options) {
		o.insecure = false
		o.tlsConfig, o.tlsErr = tlsconfig.Client(cfg)
	}
}

func WithBlock(block bool) Option {
	return func(o *options) {
		o.block = block
	}
}

// WithMaxMsgSize sets the largest message the client receives and sends, in bytes (default 8 MiB each); a value
// of 0 or less keeps the default of that direction.
func WithMaxMsgSize(recv, send int) Option {
	return func(o *options) {
		if recv > 0 {
			o.maxRecvMsgSize = recv
		}
		if send > 0 {
			o.maxSendMsgSize = send
		}
	}
}

func WithDialOptions(opts ...grpc.DialOption) Option {
	return func(o *options) {
		o.extra = append(o.extra, opts...)
	}
}

// WithBearerToken attaches authorization: Bearer <token> when the caller
// has not already set that metadata key. An empty token is a no-op.
func WithBearerToken(token string) Option {
	return func(o *options) {
		o.bearerToken = strings.TrimSpace(token)
	}
}
