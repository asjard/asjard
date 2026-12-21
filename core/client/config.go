package client

import (
	"fmt"
	"time"

	"github.com/asjard/asjard/v2/core/config"
	"github.com/asjard/asjard/v2/core/constant"
	"github.com/asjard/asjard/v2/utils"
)

// Config represents the client-side configuration settings.
type Config struct {
	// Loadbalance specifies the load balancing strategy name (e.g., "roundRobin", "localityRoundRobin").
	Loadbalance string `json:"loadbalance"`
	// Interceptors defines custom user-defined interceptors for the client.
	Interceptors utils.JSONStrings `json:"interceptors"`
	// BuiltInInterceptors defines the framework-provided interceptors that run by default.
	BuiltInInterceptors utils.JSONStrings `json:"builtInInterceptors"`
	// CertFile specifies the path to the client-side TLS certificate.
	CertFile string             `json:"ccertFile"`
	Timeout  utils.JSONDuration `json:"timeout"`
}

// DefaultConfig provides the baseline settings for all clients if no specific configuration is found.
var DefaultConfig = Config{
	Timeout:             utils.JSONDuration{Duration: 60 * time.Second},
	Loadbalance:         "localityRoundRobin",
	BuiltInInterceptors: utils.JSONStrings{"panic", "preHook", "outgoingContext", "errLog", "slowLog", "validate", "cycleChainInterceptor", "circuitBreaker"},
}

// GetConfigWithProtocol retrieves the configuration for a specific protocol.
// It merges the default configuration with protocol-level overrides found in the config system.
func GetConfigWithProtocol(protocol string) Config {
	conf := DefaultConfig
	config.GetWithUnmarshal(constant.ConfigClientPrefix,
		&conf,
		config.WithChain([]string{fmt.Sprintf(constant.ConfigClientWithProtocolPrefix, protocol)}))
	return conf.complete()
}

// serverConfig retrieves the configuration for a specific server under a given protocol.
// It follows a hierarchy: Default -> Protocol Global -> Service Specific.
func serverConfig(protocol, serviceName string) Config {
	conf := DefaultConfig
	config.GetWithUnmarshal(constant.ConfigClientPrefix,
		&conf,
		config.WithChain([]string{
			fmt.Sprintf(constant.ConfigClientWithProtocolPrefix, protocol),
			fmt.Sprintf(constant.ConfigClientWithSevicePrefix, protocol, serviceName),
		}))
	return conf.complete()
}

// complete finalizes the configuration by merging built-in and custom interceptors.
// This ensures that framework essentials (like logging and validation) are always present.
func (c Config) complete() Config {
	c.Interceptors = c.BuiltInInterceptors.Merge(c.Interceptors)
	return c
}
