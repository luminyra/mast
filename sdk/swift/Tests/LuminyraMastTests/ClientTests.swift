import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import Testing
import LuminyraMast

private let base = URL(string: "https://gateway.test/api/")!

@Test func requestBinding() async throws {
    let client = try MastClient(baseURL: base, appId: "app", accessToken: { "user" }, transport: { request in
        #expect(request.httpMethod == "GET")
        #expect(request.url?.absoluteString == base.absoluteString + "v1/edge/apps/app/envs/pre%20prod/snapshot")
        #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer user")
        #expect(request.httpBody == nil)
        return (Data(#"{"release_version":1,"etag":"e","flags":{}}"#.utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    _ = try await client.snapshot(env: "pre prod")
}

@Test func rejectsUnsafeCredentials() async throws {
    #expect(throws: Mast.ClientError.self) {
        _ = try MastClient(baseURL: URL(string: "http://example.test/")!, appId: "app", accessToken: { nil })
    }
    for token in ["sk_x", "till_sk_x", "ward_sk_x", "parley_sk_x", "berth_enroll_x", "my-app_enroll_x", "Bearer bad", "x\r\ny"] {
        let client = try MastClient(baseURL: base, appId: "app", accessToken: { token }, transport: { _ in
            Issue.record("Unexpected network call")
            throw CancellationError()
        })
        await #expect(throws: Mast.ClientError.self) {
            _ = try await client.snapshot(env: "pre prod")
        }
    }
}

@Test func errorDetails() async throws {
    let client = try MastClient(baseURL: base, appId: "app", accessToken: { "user" }, transport: { _ in
        let response = HTTPURLResponse(url: base, statusCode: 429, httpVersion: nil, headerFields: ["Retry-After": "7"])!
        return (Data(#"{"details":[{"reason":"RATE_LIMITED"}]}"#.utf8), response)
    })
    do {
        _ = try await client.snapshot(env: "pre prod")
        Issue.record("Expected HTTP error")
    } catch let error as Mast.HTTPError {
        #expect(error.code == "RATE_LIMITED")
        #expect(error.status == 429)
        #expect(error.retryAfter == "7")
    }
}

@Test func reusesSnapshotOn304() async throws {
    let client = try MastClient(baseURL: base, appId: "app", transport: { request in
        #expect(request.value(forHTTPHeaderField: "Authorization") == nil)
        #expect(request.value(forHTTPHeaderField: "If-None-Match") == "e")
        return (Data(), HTTPURLResponse(url: base, statusCode: 304, httpVersion: nil, headerFields: nil)!)
    })
    let snapshot = try await client.snapshot(env: "prod", previous: .init(releaseVersion: 3, etag: "e", flags: [:]))
    #expect(snapshot.releaseVersion == 3)
}

private actor EdgeLog {
    var attempts = 0
    var batches: [[Mast.Event]] = []
    func attempt() -> Int { attempts += 1; return attempts }
    func send(_ events: [Mast.Event]) { batches.append(events) }
}

@Test func snapshotCacheAndOfflineFallback() async throws {
    let log = EdgeLog()
    let client = try MastClient(baseURL: base, appId: "app", transport: { request in
        let count = await log.attempt()
        if count > 2 { throw URLError(.notConnectedToInternet) }
        if count == 2 { #expect(request.value(forHTTPHeaderField: "If-None-Match") == "old") }
        let data = Data(#"{"release_version":1,"etag":"old","flags":{"test":{"value":true,"variant":"a"},"n":{"value":42},"s":{"value":"abc"}}}"#.utf8)
        return (data, HTTPURLResponse(url: base, statusCode: count == 1 ? 200 : 304, httpVersion: nil, headerFields: nil)!)
    })
    let runtime = try MastRuntime(client: client, env: "production")
    async let one = runtime.refresh()
    async let two = runtime.refresh()
    _ = try await [one, two]
    try await runtime.refresh()
    #expect(await log.attempts == 1)
    #expect(try await runtime.expose("test"))
    try await runtime.refresh(force: true)
    #expect(try await runtime.expose("test") == false)
    await #expect(throws: URLError.self) { try await runtime.refresh(force: true) }
    #expect(await runtime.bool("test"))
    #expect(await runtime.number("n") == 42)
    #expect(await runtime.string("s") == "abc")
    #expect(await runtime.string("test", fallback: "unknown") == "unknown")
    await runtime.stop()
    #expect(await runtime.bool("test") == false)
    await #expect(throws: MastRuntime.QueueError.self) { try await runtime.track("test") }
}

@Test func failedBatchRetainsIdentity() async throws {
    let log = EdgeLog()
    let client = try MastClient(baseURL: base, appId: "app", anonymousId: "guest", transport: { request in
        let batch = try JSONDecoder().decode(Mast.Batch.self, from: request.httpBody!)
        await log.send(batch.events)
        if await log.attempt() == 1 { throw URLError(.timedOut) }
        let data = Data(#"{"accepted":0,"deduplicated":1,"rejected":1,"errors":["bad"]}"#.utf8)
        return (data, HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    let runtime = try MastRuntime(client: client, env: "test")
    let id = try await runtime.track("view")
    try await runtime.track("click")
    await #expect(throws: URLError.self) { try await runtime.flush() }
    #expect(await runtime.pendingCount == 2)
    try await runtime.flush()
    #expect(await runtime.pendingCount == 0)
    let batches = await log.batches
    #expect(batches.count == 2)
    for events in batches {
        #expect(events.first?.anonymousId == "guest")
        #expect(events.first?.eventId == id)
    }
    await runtime.stop()
}

@Test(.timeLimit(.minutes(1))) func thresholdAutomaticallyDrains() async throws {
    let events = AsyncStream<Int>.makeStream()
    let client = try MastClient(baseURL: base, appId: "app", transport: { _ in
        let data = Data(#"{"accepted":2,"deduplicated":0,"rejected":0}"#.utf8)
        return (data, HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    let runtime = try MastRuntime(client: client, env: "test", batchSize: 2) {
        events.continuation.yield((try? $0.get().accepted) ?? -1)
    }
    try await runtime.track("one")
    try await runtime.track("two")
    var iterator = events.stream.makeAsyncIterator()
    #expect(await iterator.next() == 2)
    #expect(await runtime.pendingCount == 0)
    await runtime.stop()
}
