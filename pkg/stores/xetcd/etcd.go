package xetcd

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/asjard/asjard/v2/core/bootstrap"
	"github.com/asjard/asjard/v2/core/config"
	"github.com/asjard/asjard/v2/core/logger"
	"github.com/asjard/asjard/v2/core/security"
	"github.com/asjard/asjard/v2/core/status"
	"github.com/asjard/asjard/v2/utils"
	clientv3 "go.etcd.io/etcd/client/v3"
)

const (
	// DefaultClientName is the identifier for the primary etcd connection.
	DefaultClientName = "default"
)

// ClientManager maintains a thread-safe registry of active etcd clients.
// It also caches configurations to support real-time hot-reloading.
type ClientManager struct {
	// clients stores a map of string (name) -> *ClientConn.
	clients sync.Map

	// cm protects access to the configs map.
	cm sync.RWMutex
	// configs stores the raw connection definitions for watching changes.
	configs map[string]*ClientConnConfig
}

// ClientConn wraps the official etcd v3 client with its framework registration name.
type ClientConn struct {
	name   string
	client *clientv3.Client
}

// Config represents the top-level structure for etcd settings in the application configuration.
type Config struct {
	Clients map[string]ClientConnConfig `json:"clients"`
	Options Options                     `json:"options"`
}

// Options provides low-level tuning for the etcd gRPC connection,
// including timeouts, keep-alive settings, and TLS file paths.
type Options struct {
	AutoSyncInterval      utils.JSONDuration `json:"autoSyncInterval"`
	DialTimeout           utils.JSONDuration `json:"dialTimeout"`
	DialKeepAliveTime     utils.JSONDuration `json:"dialKeepAliveTime"`
	DialKeepAliveTimeout  utils.JSONDuration `json:"dialKeepAliveTimeout"`
	MaxCallSendMsgSize    int                `json:"maxCallSendMsgSize"`
	MaxCallRecvMsgSize    int                `json:"maxCallRecvMsgSize"`
	RejectOldCluster      bool               `json:"rejectOldCluster"`
	PermitWithoutStream   bool               `json:"permitWithoutStream"`
	MaxUnaryRetries       uint               `json:"maxUnaryRetries"`
	BackoffWaitBetween    utils.JSONDuration `json:"backoffWaitBetween"`
	BackoffJitterFraction float64            `json:"backoffJitterFraction"`
	CAFile                string             `json:"caFile"`
	CertFile              string             `json:"certFile"`
	KeyFile               string             `json:"keyFile"`
}

// ClientConnConfig defines the connection parameters for a specific etcd cluster.
type ClientConnConfig struct {
	Endpoints utils.JSONStrings `json:"endpoints"` // Cluster node addresses
	Username  string            `json:"username"`
	Password  string            `json:"password"`
	// CipherName allows the endpoints and credentials to be stored as encrypted strings.
	CipherName   string         `json:"cipherName"`
	CipherParams map[string]any `json:"cipherParams"`
	Options      Options        `json:"options"`
}

// ClientOptions used for the functional options pattern when requesting a client.
type ClientOptions struct {
	clientName string
}

// Option defines the signature for configuring client requests.
type Option func(*ClientOptions)

var (
	clientManager *ClientManager
	// defaultOptions provides sensible framework defaults for etcd clusters.
	defaultOptions = Options{
		AutoSyncInterval:     utils.JSONDuration{},
		DialTimeout:          utils.JSONDuration{Duration: 3 * time.Second},
		DialKeepAliveTime:    utils.JSONDuration{Duration: 3 * time.Second},
		DialKeepAliveTimeout: utils.JSONDuration{Duration: 5 * time.Second},
		MaxCallSendMsgSize:   2 * 1024 * 1024,
		MaxCallRecvMsgSize:   math.MaxInt32,
	}
)

func init() {
	clientManager = &ClientManager{configs: make(map[string]*ClientConnConfig)}
	// Register the manager as a bootstrap initiator to ensure etcd is ready before the server starts.
	bootstrap.AddInitiator(clientManager)
}

// WithClientName sets the specific named client to be retrieved.
func WithClientName(clientName string) func(*ClientOptions) {
	return func(opt *ClientOptions) {
		if clientName != "" {
			opt.clientName = clientName
		}
	}
}

// Client retrieves an already established etcd client from the registry.
func Client(opts ...Option) (*clientv3.Client, error) {
	options := defaultClientOptions()
	for _, opt := range opts {
		opt(options)
	}
	conn, ok := clientManager.clients.Load(options.clientName)
	if !ok {
		logger.Error("etcd not found", "name", options.clientName)
		return nil, status.DatabaseNotFoundError()
	}
	client, ok := conn.(*ClientConn)
	if !ok {
		logger.Error("invalid etcd client, must be *ClientConn", "current", fmt.Sprintf("%T", conn))
		return nil, status.InternalServerError()
	}
	return client.client, nil
}

// NewClient creates a one-off etcd client based on the current configuration name.
func NewClient(opts ...Option) (*clientv3.Client, error) {
	options := defaultClientOptions()
	for _, opt := range opts {
		opt(options)
	}
	clientManager.cm.RLock()
	connConf, ok := clientManager.configs[options.clientName]
	clientManager.cm.RUnlock()
	if !ok {
		logger.Error("etcd not found", "name", options.clientName)
		return nil, status.DatabaseNotFoundError()
	}
	return clientManager.newClient(options.clientName, connConf)
}

// Start initiates the configuration loading and watching process.
func (m *ClientManager) Start() error {
	clients, err := m.loadAndWatchConfig()
	if err != nil {
		return err
	}
	return m.newClients(clients)
}

// Stop gracefully closes all active etcd clients.
func (m *ClientManager) Stop() {
	m.clients.Range(func(key, value any) bool {
		conn, ok := value.(*ClientConn)
		if ok {
			if err := conn.client.Close(); err != nil {
				logger.Error("close etcd client fail", "client", conn.name, "err", err)
			}
			m.clients.Delete(key)
		}
		return true
	})
}

// newClients establishes new physical connections for each configuration provided.
// Existing clients with the same name are closed before being replaced.
func (m *ClientManager) newClients(clients map[string]*ClientConnConfig) error {
	for name, cfg := range clients {
		logger.Debug("connect to etcd", "name", name, "cfg", cfg)
		client, err := m.newClient(name, cfg)
		if err != nil {
			return fmt.Errorf("connect to etcd '%s' fail: %v", name, err)
		}
		if old, ok := m.clients.Load(name); ok {
			if conn, ok := old.(*ClientConn); ok && conn.client != nil {
				if err := conn.client.Close(); err != nil {
					logger.Error("close etcd client fail", "client", name, "err", err)
				}
			}
		}
		m.clients.Store(name, &ClientConn{
			name:   name,
			client: client,
		})
		logger.Debug("connect to etcd success", "name", name)
	}
	return nil
}

// newClientConfig converts the framework config into the official etcd client configuration.
// It handles secure decryption of credentials and TLS certificate loading.
func (m *ClientManager) newClientConfig(cfg *ClientConnConfig) (clientv3.Config, error) {
	clientConfig := clientv3.Config{
		Endpoints:             cfg.Endpoints,
		AutoSyncInterval:      cfg.Options.AutoSyncInterval.Duration,
		DialTimeout:           cfg.Options.DialTimeout.Duration,
		DialKeepAliveTime:     cfg.Options.DialKeepAliveTime.Duration,
		DialKeepAliveTimeout:  cfg.Options.DialKeepAliveTimeout.Duration,
		Username:              cfg.Username,
		Password:              cfg.Password,
		RejectOldCluster:      cfg.Options.RejectOldCluster,
		PermitWithoutStream:   cfg.Options.PermitWithoutStream,
		MaxUnaryRetries:       cfg.Options.MaxUnaryRetries,
		BackoffWaitBetween:    cfg.Options.BackoffWaitBetween.Duration,
		BackoffJitterFraction: cfg.Options.BackoffJitterFraction,
	}
	// Decrypt sensitive information if a cipher is provided.
	if cfg.CipherName != "" {
		var err error
		cipherOptions := []security.Option{security.WithCipherName(cfg.CipherName), security.WithParams(cfg.CipherParams)}
		clientConfig.Username, err = security.Decrypt(cfg.Username, cipherOptions...)
		if err != nil {
			return clientConfig, err
		}
		clientConfig.Password, err = security.Decrypt(cfg.Password, cipherOptions...)
		if err != nil {
			return clientConfig, err
		}
		endpoints := make([]string, len(cfg.Endpoints))
		for idx, item := range cfg.Endpoints {
			plainText, err := security.Decrypt(item, cipherOptions...)
			if err != nil {
				return clientConfig, err
			}
			endpoints[idx] = plainText
		}
		clientConfig.Endpoints = endpoints
	}
	// Configure TLS/SSL if certificate files are specified.
	if cfg.Options.CAFile != "" && cfg.Options.CertFile != "" && cfg.Options.KeyFile != "" {
		cfg.Options.CAFile = filepath.Join(utils.GetCertDir(), cfg.Options.CAFile)
		if !utils.IsPathExists(cfg.Options.CAFile) {
			return clientConfig, fmt.Errorf("cafile %s not found", cfg.Options.CAFile)
		}
		cfg.Options.CertFile = filepath.Join(utils.GetCertDir(), cfg.Options.CertFile)
		if !utils.IsPathExists(cfg.Options.CertFile) {
			return clientConfig, fmt.Errorf("certFile %s not found", cfg.Options.CertFile)
		}
		cfg.Options.KeyFile = filepath.Join(utils.GetCertDir(), cfg.Options.KeyFile)
		if !utils.IsPathExists(cfg.Options.KeyFile) {
			return clientConfig, fmt.Errorf("keyFile %s not found", cfg.Options.KeyFile)
		}
		cert, err := tls.LoadX509KeyPair(cfg.Options.CertFile, cfg.Options.KeyFile)
		if err != nil {
			return clientConfig, err
		}
		caData, err := os.ReadFile(cfg.Options.CAFile)
		if err != nil {
			return clientConfig, err
		}
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(caData)
		clientConfig.TLS = &tls.Config{
			Certificates: []tls.Certificate{cert},
			RootCAs:      pool,
		}
	}
	return clientConfig, nil
}

// newClient creates an etcd client and verifies connectivity to all endpoints immediately.
func (m *ClientManager) newClient(name string, cfg *ClientConnConfig) (*clientv3.Client, error) {
	clientConfig, err := m.newClientConfig(cfg)
	if err != nil {
		return nil, err
	}
	client, err := clientv3.New(clientConfig)
	if err != nil {
		return nil, err
	}
	// Fail-fast health check: verify the status of each node in the cluster.
	for _, endpoint := range clientConfig.Endpoints {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.Options.DialTimeout.Duration)
		_, err = client.Status(ctx, endpoint)
		cancel()
		if err != nil {
			return nil, err
		}
	}

	return client, nil
}

// loadAndWatchConfig loads initial settings and registers a callback for live updates.
func (m *ClientManager) loadAndWatchConfig() (map[string]*ClientConnConfig, error) {
	clients, err := m.loadConfig()
	if err != nil {
		return clients, err
	}
	config.AddPatternListener("asjard.stores.etcd.*", m.watch)
	return clients, nil
}

// loadConfig retrieves settings from the core configuration system and handles defaults.
func (m *ClientManager) loadConfig() (map[string]*ClientConnConfig, error) {
	clients := make(map[string]*ClientConnConfig)
	options := defaultOptions
	if err := config.GetWithUnmarshal("asjard.stores.etcd.options", &options); err != nil {
		return clients, err
	}
	if err := config.GetWithUnmarshal("asjard.stores.etcd.clients", &clients); err != nil {
		return clients, err
	}
	for name, client := range clients {
		client.Options = options
		if err := config.GetWithUnmarshal(fmt.Sprintf("asjard.stores.etcd.clients.%s.options", name), &client.Options); err != nil {
			return clients, err
		}
	}
	m.cm.Lock()
	m.configs = clients
	m.cm.Unlock()
	return clients, nil
}

// watch is the event handler for real-time configuration changes.
func (m *ClientManager) watch(event *config.Event) {
	clients, err := m.loadConfig()
	if err != nil {
		logger.Error("load etcd config fail", "err", err)
		return
	}
	// Update or create new clients.
	if err := m.newClients(clients); err != nil {
		logger.Error("new clients fail", "err", err)
		return
	}
	// Remove clients that are no longer present in the updated configuration.
	m.clients.Range(func(key, value any) bool {
		if _, ok := clients[key.(string)]; ok {
			return true
		}
		logger.Debug("delete etcd client", "client", key)
		if conn, ok := value.(*ClientConn); ok && conn.client != nil {
			if err := conn.client.Close(); err != nil {
				logger.Error("close etcd client fail", "client", key, "err", err)
			}
		}
		m.clients.Delete(key)
		return true
	})
}

func defaultClientOptions() *ClientOptions {
	return &ClientOptions{
		clientName: DefaultClientName,
	}
}
