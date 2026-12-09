package xamqp

import (
	"context"
	"fmt"
	"maps"
	"math"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/asjard/asjard/v2/core/config"
	"github.com/asjard/asjard/v2/core/logger"
	"github.com/asjard/asjard/v2/core/runtime"
	"github.com/asjard/asjard/v2/core/server"
	"github.com/asjard/asjard/v2/pkg/stores/xamqp"
	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	// Protocol defines the server type for the framework registry.
	Protocol = "amqp"
)

// AmqpServer defines the AMQP consumer server.
// It manages the underlying connection and maps RabbitMQ messages to service handlers.
type AmqpServer struct {
	conf    Config
	options *server.ServerOptions
	app     runtime.APP

	conn   *xamqp.ClientConn // Wrapped AMQP connection
	ch     *amqp.Channel     // Active AMQP channel
	mu     sync.RWMutex
	done   chan struct{}
	reconn chan struct{}

	// sessionCancel cancels background watchers/consumers belonging to the previous channel.
	sessionCancel context.CancelFunc

	svcs     []Handler    // Registered business logic handlers
	tasks    atomic.Int32 // Counter for active processing tasks (for graceful shutdown)
	stopping atomic.Bool
}

var (
	_ server.Server = &AmqpServer{}
)

func init() {
	// Register the AMQP server factory with the core framework.
	server.AddServer(Protocol, New)
}

// New initializes the server by loading configuration from "asjard.servers.amqp".
func New(options *server.ServerOptions) (server.Server, error) {
	conf := defaultConfig()
	if err := config.GetWithUnmarshal("asjard.servers.amqp", &conf); err != nil {
		return nil, err
	}
	return MustNew(conf, options)
}

// MustNew establishes the initial connection and prepares the server struct.
func MustNew(conf Config, options *server.ServerOptions) (server.Server, error) {
	if !conf.Enabled {
		return &AmqpServer{}, nil
	}
	return &AmqpServer{
		conf:    conf,
		options: options,
		done:    make(chan struct{}),
		reconn:  make(chan struct{}, 1),
	}, nil
}

// AddHandler validates and registers a service handler to the server.
func (s *AmqpServer) AddHandler(handler any) error {
	h, ok := handler.(Handler)
	if !ok {
		return fmt.Errorf("invalid handler, %T must implement *amqp.AmqpServiceDesc", handler)
	}
	return s.addHandler(h)
}

// Start opens the channel and starts the keepalive monitor.
func (s *AmqpServer) Start(startErr chan error) error {

	if err := s.start(); err != nil {
		return err
	}
	return s.keepalive()
}

// Stop closes the channel and waits for active tasks to complete (graceful shutdown).
func (s *AmqpServer) Stop() {
	if s.stopping.CompareAndSwap(false, true) {
		if s.done != nil {
			close(s.done)
		}
	}
	s.mu.Lock()
	ch := s.ch
	cancel := s.sessionCancel
	s.sessionCancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if ch != nil && !ch.IsClosed() {
		_ = ch.Close()
	}
	// Block until all in-flight messages are processed.
	for {
		if s.tasks.Load() <= 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (s *AmqpServer) Protocol() string { return Protocol }
func (s *AmqpServer) ListenAddresses() server.AddressConfig {
	return server.AddressConfig{}
}

func (s *AmqpServer) Enabled() bool {
	return s.conf.Enabled
}

// addHandler stores the service and validates it against the generated descriptor.
func (s *AmqpServer) addHandler(handler Handler) error {
	desc := handler.AmqpServiceDesc()
	if desc == nil {
		return nil
	}
	ht := reflect.TypeOf(desc.HandlerType).Elem()
	st := reflect.TypeOf(handler)
	if !st.Implements(ht) {
		return fmt.Errorf("found the handler of type %v that does not satisfy %v", st, ht)
	}
	s.svcs = append(s.svcs, handler)
	return nil
}

// keepalive listens for unexpected channel closures and triggers reconnection.
func (s *AmqpServer) keepalive() error {
	go func() {
		for {
			select {
			case <-s.done:
				return
			case <-s.reconn:
				s.reconnect()
			}
		}
	}()
	return nil
}

func (s *AmqpServer) requestReconnect() {
	if s.stopping.Load() || s.reconn == nil {
		return
	}
	select {
	case s.reconn <- struct{}{}:
	default:
	}
}

// reconnect implements an exponential backoff strategy to restore the connection.
func (s *AmqpServer) reconnect() {
	duration := time.Second
	for {
		if s.stopping.Load() {
			return
		}
		if err := s.start(); err == nil {
			logger.Info("server reconnect to amqp success")
			return
		} else {
			logger.Error("server reconnect to amqp fail", "err", err)
		}
		time.Sleep(duration)
		duration += time.Second
		if duration >= time.Second*10 {
			duration = time.Second * 10
		}
	}
}

// start performs the heavy lifting: declaring queues, exchanges, and bindings.
func (s *AmqpServer) start() error {
	conn, err := xamqp.Client(xamqp.WithClientName(s.conf.ClientName))
	if err != nil {
		return err
	}
	ch, err := conn.Channel()
	if err != nil {
		return err
	}

	sessionCtx, sessionCancel := context.WithCancel(context.Background())

	s.mu.Lock()
	oldCh := s.ch
	oldCancel := s.sessionCancel
	s.conn = conn
	s.ch = ch
	s.sessionCancel = sessionCancel
	s.mu.Unlock()

	// Stop previous session watchers before closing the old channel.
	if oldCancel != nil {
		oldCancel()
	}
	if oldCh != nil && !oldCh.IsClosed() {
		_ = oldCh.Close()
	}

	// Only watch channel-level signals. Connection NotifyClose must NOT be
	// registered per reconnect: amqp091 keeps those listeners until the
	// connection itself closes, which leaks memory on channel-only reconnects.
	// Connection drops also close the channel, so channelClosed is enough.
	channelClosed := ch.NotifyClose(make(chan *amqp.Error, 1))
	consumerCancelled := ch.NotifyCancel(make(chan string, 1))
	s.watch(sessionCtx, ch, channelClosed, consumerCancelled)

	r := ch.NotifyReturn(make(chan amqp.Return, 1))
	go s.notifyReturn(sessionCtx, r)

	// Apply Quality of Service (QoS) settings like PrefetchCount.
	if err := ch.Qos(s.conf.PrefetchCount, s.conf.PrefetchSize, s.conf.Global); err != nil {
		_ = ch.Close()
		sessionCancel()
		return err
	}

	for _, svc := range s.svcs {
		desc := svc.AmqpServiceDesc()
		if desc == nil {
			continue
		}
		for _, method := range desc.Methods {
			if method.Handler == nil {
				continue
			}
			if err := s.declareAndRun(sessionCtx, ch, svc, method); err != nil {
				_ = ch.Close()
				sessionCancel()
				return err
			}
		}
	}
	return nil
}

func (s *AmqpServer) watch(sessionCtx context.Context, ch *amqp.Channel, channelClosed chan *amqp.Error, consumerCancelled chan string) {
	go func() {
		select {
		case <-s.done:
			return
		case <-sessionCtx.Done():
			return
		case err, ok := <-channelClosed:
			if s.stopping.Load() || !s.isActiveChannel(ch) {
				return
			}
			if ok && err != nil {
				logger.Error("amqp channel closed, start reconnect", "err", err)
			} else {
				logger.Warn("amqp channel closed, start reconnect")
			}
		case consumer, ok := <-consumerCancelled:
			if s.stopping.Load() || !s.isActiveChannel(ch) {
				return
			}
			if ok {
				logger.Warn("amqp consumer cancelled, start reconnect", "consumer", consumer)
			} else {
				logger.Warn("amqp consumer cancelled, start reconnect")
			}
		}
		s.requestReconnect()
	}()
}

func (s *AmqpServer) isActiveChannel(ch *amqp.Channel) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ch == ch
}

func (s *AmqpServer) declareAndRun(sessionCtx context.Context, ch *amqp.Channel, svc Handler, method MethodDesc) error {
	// Idempotently declare the queue.
	queue, err := ch.QueueDeclare(method.Queue, method.Durable, method.AutoDelete, method.Exclusive, method.NoWait, method.Table)
	if err != nil {
		return err
	}
	// If an exchange is specified, declare it and bind the queue.
	if method.Exchange != "" {
		if err := ch.ExchangeDeclare(method.Exchange,
			method.Kind, method.Durable, method.AutoDelete, method.Internal, method.NoWait, method.Table); err != nil {
			return err
		}
		if err := ch.QueueBind(queue.Name, method.Route, method.Exchange, method.NoWait, method.Table); err != nil {
			return err
		}
	}
	if method.RetryExchange != "" {
		retryTable := amqp.Table{}
		maps.Copy(retryTable, method.Table)
		retryTable["x-delayed-type"] = "direct"
		if err := ch.ExchangeDeclare(method.RetryExchange,
			"x-delayed-message", method.Durable, method.AutoDelete, method.Internal, method.NoWait, retryTable); err != nil {
			return err
		}
		if err := ch.QueueBind(queue.Name, method.RetryRoute, method.RetryExchange, method.NoWait, method.Table); err != nil {
			return err
		}
	}
	if method.DelayQueue != "" {
		_, err := ch.QueueDeclare(method.DelayQueue, method.Durable, method.AutoDelete, method.Exclusive, method.NoWait, amqp.Table{
			"x-dead-letter-exchange":    method.Exchange,
			"x-dead-letter-routing-key": method.Route,
		})
		if err != nil {
			return err
		}
	}
	// Start the actual consumption process.
	msgs, err := ch.Consume(queue.Name, method.Consumer, method.AutoAck, method.Exclusive, method.NoLocal, method.NoWait, method.Table)
	if err != nil {
		return err
	}
	go s.run(sessionCtx, ch, msgs, svc, method)
	return nil
}

// run processes the message delivery stream for a specific queue.
func (s *AmqpServer) run(sessionCtx context.Context, ch *amqp.Channel, msgs <-chan amqp.Delivery, svc Handler, method MethodDesc) {
	var workPool chan struct{}
	if s.conf.PrefetchCount > 0 {
		workPool = make(chan struct{}, s.conf.PrefetchCount)
	}
	defer func() {
		if !s.stopping.Load() && s.isActiveChannel(ch) {
			logger.Warn("amqp delivery channel closed, start reconnect")
			s.requestReconnect()
		}
	}()
	for {
		select {
		case <-s.done:
			return
		case <-sessionCtx.Done():
			return
		case msg, ok := <-msgs:
			if !ok {
				return
			}
			if workPool != nil {
				select {
				case <-s.done:
					return
				case <-sessionCtx.Done():
					return
				case workPool <- struct{}{}:
				}
			}
			go s.handleDelivery(workPool, msg, svc, method)
		}
	}
}

func (s *AmqpServer) handleDelivery(workPool chan struct{}, msg amqp.Delivery, svc Handler, method MethodDesc) {
	s.tasks.Add(1)
	defer func() {
		s.tasks.Add(-1)
		if workPool != nil {
			<-workPool
		}
		if r := recover(); r != nil {
			_ = msg.Nack(false, true)
		}
	}()
	if _, err := method.Handler(NewContext(context.Background(), msg), svc, s.options.Interceptor); err == nil {
		_ = msg.Ack(false)
	} else {
		s.retry(msg, method)
	}
}

func (s *AmqpServer) notifyReturn(sessionCtx context.Context, r <-chan amqp.Return) {
	for {
		select {
		case <-s.done:
			return
		case <-sessionCtx.Done():
			return
		case msg, ok := <-r:
			if !ok {
				return
			}
			logger.Error("delivery msg returned", "return", msg)
		}
	}
}

const (
	retryHeaderKey = "x-retry-counts"
)

func (s *AmqpServer) retry(msg amqp.Delivery, method MethodDesc) {
	if method.FixedRetry != nil {
		s.fixedRetry(msg, method)
		return
	}

	if method.BackoffRetry != nil {
		s.backoffRetry(msg, method)
		return
	}

	msg.Nack(false, method.ReQueue)
}

func (s *AmqpServer) fixedRetry(msg amqp.Delivery, method MethodDesc) {
	maxRetries := len(method.FixedRetry.RetryDelays)

	count, ok := msg.Headers[retryHeaderKey].(int32)
	if !ok {
		count = 0
	}

	if count >= int32(maxRetries) {
		msg.Nack(false, false)
		logger.Warn("message after fixed retry delivery still fail", "exchange", msg.Exchange, "msg", msg.Body)
		return
	}
	s.retryPublish(msg, method, count, method.FixedRetry.RetryDelays[count])
}

func (s *AmqpServer) backoffRetry(msg amqp.Delivery, method MethodDesc) {

	count, ok := msg.Headers[retryHeaderKey].(int32)
	if !ok {
		count = 0
	}

	if method.BackoffRetry.MaxRetries > 0 && count >= method.BackoffRetry.MaxRetries {
		msg.Nack(false, false)
		logger.Warn("message after backoff retry delivery still fail", "exchange", msg.Exchange, "msg", msg.Body)
		return
	}

	// initial * (multiplier ^ attempt)
	delay := max(method.BackoffRetry.InitialDelayMs*int32(math.Pow(float64(method.BackoffRetry.Multiplier), float64(count))), method.BackoffRetry.InitialDelayMs)

	if method.BackoffRetry.MaxDelayMs > 0 && delay > method.BackoffRetry.MaxDelayMs {
		delay = method.BackoffRetry.MaxDelayMs
	}

	s.retryPublish(msg, method, count, delay)
}

func (s *AmqpServer) retryPublish(msg amqp.Delivery, method MethodDesc, count, delay int32) {
	headers := amqp.Table{}
	for k, v := range msg.Headers {
		headers[k] = v
	}
	headers["x-delay"] = int64(delay)
	headers[retryHeaderKey] = count + 1

	s.mu.RLock()
	ch := s.ch
	s.mu.RUnlock()
	if ch == nil || ch.IsClosed() {
		_ = msg.Nack(false, true)
		return
	}
	if err := ch.Publish(method.RetryExchange, method.RetryRoute, false, false, amqp.Publishing{
		Headers:      headers,
		Body:         msg.Body,
		ContentType:  method.ContentType,
		DeliveryMode: amqp.Persistent,
	}); err != nil {
		logger.Error("republish msg to retry queue fail",
			"retry_exchange", method.RetryExchange, "retry_queue", method.RetryQueue, "err", err)
		_ = msg.Nack(false, true)
		return
	}
	_ = msg.Ack(false)
}
