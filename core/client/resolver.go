package client

import (
	"fmt"
	"sync"

	"github.com/asjard/asjard/v2/core/constant"
	"github.com/asjard/asjard/v2/core/logger"
	"github.com/asjard/asjard/v2/core/registry"
	"github.com/asjard/asjard/v2/core/runtime"
	"google.golang.org/grpc/attributes"
	"google.golang.org/grpc/resolver"
)

// AddressAttrKey is an empty struct used as a key for storing registry.Instance
// metadata within RPC address attributes.
type AddressAttrKey struct{}

// ListenAddressKey is used as a marker key in address attributes to identify
// a local listening address.
type ListenAddressKey struct{}

// AdvertiseAddressKey is used as a marker key in address attributes to identify
// a publicly accessible broadcast (advertise) address.
type AdvertiseAddressKey struct{}

// ClientBuilder implements the RPC resolver.Builder interface.
// It parses the custom Asjard scheme to create a resolver that watches for service changes.
type ClientBuilder struct{}

var _ resolver.Builder = &ClientBuilder{}

// Build creates a new resolver for the given target.
// The target URL format is: asjard://[protocol]/[serviceName]?instanceID=[id]&registryName=[name]
func (c *ClientBuilder) Build(target resolver.Target, cc resolver.ClientConn, opts resolver.BuildOptions) (resolver.Resolver, error) {
	query := target.URL.Query()

	protocol := target.URL.Host
	serviceName := target.Endpoint()
	instanceID := query.Get("instanceID")
	registryName := query.Get("registryName")

	app := runtime.GetAPP()
	listenerName := fmt.Sprintf("%s_clientResolver_%s_%s",
		constant.Framework,
		protocol,
		serviceName)
	options := []registry.Option{
		registry.WithServiceName(serviceName),
		registry.WithProtocol(protocol),
		registry.WithEnvironment(app.Environment),
		registry.WithApp(app.App),
	}
	if instanceID != "" {
		options = append(options, registry.WithInstanceID(instanceID))
	}
	if registryName != "" {
		options = append(options, registry.WithRegistryName(registryName))
	}
	cr := &clientResolver{
		cc:           cc,
		protocol:     protocol,
		serviceName:  serviceName,
		instanceID:   instanceID,
		registryName: registryName,
		listenerName: listenerName,
		options:      options,
	}

	// Watch enables real-time updates when instances join or leave.
	registry.AddListener(append(options, registry.WithWatch(listenerName, cr.watch))...)

	// Trigger initial resolution immediately upon building.
	cr.ResolveNow(resolver.ResolveNowOptions{})

	return cr, nil
}

// Scheme returns the naming scheme supported by this builder (default: "asjard").
func (*ClientBuilder) Scheme() string {
	return constant.Framework
}

// clientResolver implements the gRPC resolver.Resolver interface.
// It bridges the gRPC connection and the Asjard service discovery system.
type clientResolver struct {
	cc resolver.ClientConn
	// protocol defines the communication method (e.g., grpc, http).
	protocol string
	// serviceName is the name of the target service in the registry.
	serviceName string
	// instanceID optionally filters for a specific service instance.
	instanceID string
	// registryName optionally specifies which discovery backend to query.
	registryName string
	// // instanceId -> instance
	// instances sync.Map

	listenerName string

	options []registry.Option

	// updateMu coalesces registry events so each burst runs a single update goroutine.
	updateMu sync.Mutex
	updating bool
	pending  bool
}

// Close cleans up the resolver by removing the listener from the registry.
func (r *clientResolver) Close() {
	registry.RemoveListener(r.listenerName)
}

// ResolveNow fetches the latest service list from the discovery center.
// It configures registry options based on the current application runtime and target parameters.
func (r *clientResolver) ResolveNow(_ resolver.ResolveNowOptions) {
	r.update(registry.PickServices(r.options...))
}

// update transforms registry instances into gRPC-compatible resolver addresses
// and pushes them to the gRPC ClientConn.
func (r *clientResolver) update(instances []*registry.Instance) {
	addresses := []resolver.Address{}
	for _, instance := range instances {
		attr := attributes.New(AddressAttrKey{}, instance)
		endpoint, ok := instance.Service.GetEndpoint(r.protocol)
		if ok {
			// Process both Listen and Advertise addresses for the instance.
			if len(endpoint.Listen) != 0 {
				for _, addr := range endpoint.Listen {
					logger.Debug("client resolver add addr", "addr", addr)
					addresses = append(addresses, resolver.Address{
						Addr:       addr,
						Attributes: attr.WithValue(ListenAddressKey{}, true),
					})
				}
			}
			if len(endpoint.Advertise) != 0 {
				for _, addr := range endpoint.Advertise {
					logger.Debug("client resolver add addr", "addr", addr)
					addresses = append(addresses, resolver.Address{
						Addr:       addr,
						Attributes: attr.WithValue(AdvertiseAddressKey{}, true),
					})
				}
			}
		}
	}

	logger.Debug("updating state with addresses", "addresses", addresses)
	if len(addresses) == 0 {
		return
	}
	// UpdateState triggers the gRPC Balancer to re-evaluate the connection pool.
	if err := r.cc.UpdateState(resolver.State{
		Addresses: addresses,
	}); err != nil {
		logger.Error("update state fail",
			"resolve_protocol", r.protocol,
			"resolve_service", r.serviceName,
			"resolve_instance", r.instanceID,
			"resolve_registry", r.registryName,
			"addresses", addresses,
			"err", err)
	}
}

// watch is the callback function triggered by the registry when service instances change.
// Events are coalesced: concurrent notifications mark pending work instead of spawning
// unbounded goroutines.
func (r *clientResolver) watch(_ *registry.Event) {
	r.scheduleUpdate()
}

func (r *clientResolver) scheduleUpdate() {
	r.updateMu.Lock()
	if r.updating {
		r.pending = true
		r.updateMu.Unlock()
		return
	}
	r.updating = true
	r.updateMu.Unlock()
	go r.runUpdates()
}

func (r *clientResolver) runUpdates() {
	for {
		r.update(registry.PickServices(r.options...))
		r.updateMu.Lock()
		if !r.pending {
			r.updating = false
			r.updateMu.Unlock()
			return
		}
		r.pending = false
		r.updateMu.Unlock()
	}
}
