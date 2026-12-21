## 拦截器名称

outgoingContext

## 支持协议

- gRPC 客户端（从 REST/MCP 等实现 `TraceCarrier` 的上下文桥接）

## 功能

- 将 HTTP 请求头（REST/MCP）注入到 gRPC 的 outgoing metadata 中
- 默认透传 Traceparent、Authorization 等，便于跨协议保持鉴权与链路追踪

## 配置

```yaml
asjard:
  ## 拦截器相关配置
  interceptors:
    ## 客户端拦截器
    client:
      ## HTTP 请求头注入到 rpc 的 outgoing context
      outgoingContext:
        ## 允许注入的请求头
        # allowHeaders: ""
        ## 内建允许注入的请求头
        # builtInAllowHeaders:
        #   - x-request-region
        #   - x-request-az
        #   - x-request-id
        #   - x-request-instance
        #   - X-Forwarded-For
        #   - Traceparent
        #   - Authorization
```
