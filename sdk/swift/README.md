# LuminyraMast

Swift 6.2 用户端 SDK，支持 iOS 16、Mac Catalyst 16 和 macOS 13 起的系统。提供功能开关快照和事件批量上报能力，运行时仅依赖系统框架。

## Swift Package Manager

在应用的 `Package.swift` 中引用相邻仓库，再把产品加入应用目标的依赖列表。

```swift
// Package.dependencies
.package(path: "../mast")

// Target.dependencies
.product(name: "LuminyraMast", package: "mast")
```

远程集成使用仓库根地址 `https://github.com/luminyra/mast.git`，选择已包含此客户端的提交或标签。

## 使用

```swift
import Foundation
import LuminyraMast

func example(baseURL: URL, appId: String, token: @escaping Mast.AccessToken) async throws {
    let client = try MastClient(baseURL: baseURL, appId: appId, accessToken: token)
    let result = try await client.snapshot(env: "prod")
    // 在应用中使用 result
    _ = result
}
```

可省略 `accessToken` 访问匿名能力。初始化可传 `anonymousId`、`platform` 和 `version`。同一应用、环境和身份可用 `snapshot(env: "prod", previous: result)` 发送 `If-None-Match`，收到 304 才返回原快照。切换账号时清空已有快照。通过 `ingest` 提交事件批次。

`baseURL` 使用可信 HTTPS 地址，允许路径前缀，只有回环地址允许 HTTP。`accessToken` 在需要认证时读取当前用户的原始访问令牌，不含 `Bearer ` 前缀。不要在应用中嵌入服务密钥。默认传输使用 `URLSession` 并拒绝重定向。测试可注入 `transport`，自定义传输也需拒绝重定向。请求超过 30 秒没有收到数据会超时，长轮询另加等待时间。

`Mast.ClientError` 表示客户端校验或响应格式错误。`Mast.HTTPError` 提供 `status`、`code`、`message`、原始 `details` 和 `retryAfter`。网络错误、取消和解码错误原样抛出。请避免记录完整响应内容。

所有方法见 [API.swift](Sources/LuminyraMast/API.swift)。

类型由 [契约](../../sdk/contract/openapi.json) 生成，Go 测试会比对契约与服务端接口。三端共用[同一个生成器](../typescript/tool/generate.mjs)。修改契约后，使用 Node.js 在仓库根目录执行以下操作，应用构建无须 Node.js。

```sh
cd sdk/typescript
npm ci
npm run generate
```

在 Luminyra 工作区中，从本仓库根目录通过 `tug dev run -only mast -- swift test -j 2` 验证，远端需已配置 Swift 6.2。测试使用模拟传输，不访问真实用户数据。

## 缓存、曝光与事件队列

```swift
let runtime = try MastRuntime(client: client, env: "prod")
try await runtime.refresh()
if await runtime.bool("new_home", fallback: false) {
    try await runtime.expose("new_home")
}
try await runtime.track("home_opened", properties: ["source": .string("tab")])
try await runtime.flush()
```

刷新共享并发请求，默认复用 60 秒内的缓存，`refresh(force: true)` 可提前发起 ETag 条件请求。刷新失败会抛错并保留旧快照。`bool`、`string`、`number`、`json` 只读缓存，缺项或类型不符时返回指定的回退值。真正展示实验内容时调用 `expose`，同一发布和变体只记录一次。

默认每批 50 条，满批或等待 30 秒后自动发送。内存上限 1000 条，满时抛出 `QueueError.full`。请求失败保留原事件 ID 重试，服务端已明确拒绝的事件通过 `onBatch` 查看，不会重复入队。不同应用、环境和身份各用一个实例。切换账号前先尝试 `flush()`，再 `await runtime.stop()` 取消任务、清空缓存和队列。进程退出不会保留待发事件。
