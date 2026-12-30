import Foundation

/// One app, environment and identity. Keep a separate runtime per signed-in user or guest.
public actor MastRuntime {
    public enum QueueError: Error { case full, stopped }
    private let client: MastClient
    private let env: String
    private let ttl: Duration
    private let batchSize: Int
    private let capacity: Int
    private let interval: Duration
    private let onBatch: @Sendable (Result<Mast.IngestResult, Error>) -> Void
    private var snapshot: Mast.FlagSnapshot?
    private var updated: ContinuousClock.Instant?
    private var refreshTask: Task<Mast.FlagSnapshot, Error>?
    private var queue: [Mast.Event] = []
    private var exposures: [String: String] = [:]
    private var flushTask: Task<Void, Error>?
    private var timer: Task<Void, Never>?
    private var stopped = false

    public init(client: MastClient, env: String, ttl: Duration = .seconds(60),
                batchSize: Int = 50, capacity: Int = 1000, flushInterval: Duration = .seconds(30),
                onBatch: @escaping @Sendable (Result<Mast.IngestResult, Error>) -> Void = { _ in }) throws {
        guard !env.isEmpty, ttl >= .zero, (1...500).contains(batchSize),
              capacity >= batchSize, flushInterval > .zero else { throw Mast.ClientError.invalidInput }
        self.client = client
        self.env = env
        self.ttl = ttl
        self.batchSize = batchSize
        self.capacity = capacity
        self.interval = flushInterval
        self.onBatch = onBatch
    }

    deinit {
        timer?.cancel()
        refreshTask?.cancel()
        flushTask?.cancel()
    }

    /// Failed refreshes preserve the last successful snapshot for synchronous, offline reads.
    @discardableResult
    public func refresh(force: Bool = false) async throws -> Mast.FlagSnapshot {
        try Task.checkCancellation()
        guard !stopped else { throw QueueError.stopped }
        if let refreshTask { return try await refreshTask.value }
        if !force, let updated, updated.duration(to: .now) < ttl, let snapshot { return snapshot }
        let task = Task { () throws -> Mast.FlagSnapshot in
            defer { refreshTask = nil }
            let value = try await client.snapshot(env: env, previous: snapshot)
            try Task.checkCancellation()
            if value.releaseVersion != snapshot?.releaseVersion { exposures.removeAll() }
            snapshot = value
            updated = .now
            return value
        }
        refreshTask = task
        return try await task.value
    }

    public func bool(_ key: String, fallback: Bool = false) -> Bool {
        guard case let .bool(value) = snapshot?.flags[key]?.value else { return fallback }
        return value
    }

    public func string(_ key: String, fallback: String = "") -> String {
        guard case let .string(value) = snapshot?.flags[key]?.value else { return fallback }
        return value
    }

    public func number(_ key: String, fallback: Decimal = 0) -> Decimal {
        guard case let .number(value) = snapshot?.flags[key]?.value else { return fallback }
        return value
    }

    public func json(_ key: String, fallback: Mast.JSONValue = .null) -> Mast.JSONValue {
        snapshot?.flags[key]?.value ?? fallback
    }

    /// Record when shown, not merely when evaluated.
    @discardableResult
    public func expose(_ key: String) throws -> Bool {
        guard !stopped else { throw QueueError.stopped }
        guard let variant = snapshot?.flags[key]?.variant, !variant.isEmpty,
              exposures[key] != variant else { return false }
        try track("$mast.exposure", properties: ["flag": .string(key), "variant": .string(variant)])
        exposures[key] = variant
        return true
    }

    public var pendingCount: Int { queue.count }

    @discardableResult
    public func track(_ name: String, value: Double? = nil, properties: [String: Mast.JSONValue] = [:]) throws -> String {
        guard !stopped else { throw QueueError.stopped }
        guard !name.isEmpty, value?.isFinite != false else { throw Mast.ClientError.invalidInput }
        guard queue.count < capacity else { throw QueueError.full }
        let id = UUID().uuidString
        queue.append(.init(name: name, eventId: id, env: env, anonymousId: client.contextHeaders["X-Anonymous-Id"],
                           source: "apple", value: value, properties: properties, occurredAt: Date().ISO8601Format()))
        schedule(immediate: queue.count >= batchSize)
        return id
    }

    private func schedule(immediate: Bool) {
        guard !stopped, flushTask == nil, !queue.isEmpty, timer == nil || immediate else { return }
        timer?.cancel()
        timer = Task { [weak self, interval] in
            if !immediate { try? await Task.sleep(for: interval) }
            await self?.fire()
        }
    }

    private func fire() async {
        guard !Task.isCancelled else { return }
        timer = nil
        try? await flush()
    }

    /// Concurrent callers join the same drain. A failed request leaves its batch intact for retry.
    public func flush() async throws {
        try Task.checkCancellation()
        guard !stopped else { throw QueueError.stopped }
        if let flushTask { return try await flushTask.value }
        guard !queue.isEmpty else { return }
        timer?.cancel()
        timer = nil
        let task = Task { () throws -> Void in
            defer {
                flushTask = nil
                schedule(immediate: false)
            }
            do {
                while !queue.isEmpty {
                    try Task.checkCancellation()
                    let batch = Array(queue.prefix(batchSize))
                    let result = try await client.ingest(.init(events: batch, sentAt: Date().ISO8601Format()))
                    try Task.checkCancellation()
                    guard [result.accepted, result.deduplicated, result.rejected].allSatisfy({ (0...batch.count).contains($0) }),
                          result.accepted + result.deduplicated + result.rejected == batch.count else {
                        throw Mast.ClientError.invalidResponse
                    }
                    queue.removeFirst(batch.count)
                    onBatch(.success(result))
                }
            } catch {
                onBatch(.failure(error))
                throw error
            }
        }
        flushTask = task
        try await task.value
    }

    /// Discard all in-memory state. Flush before this call if the current identity is still valid.
    public func stop() {
        stopped = true
        timer?.cancel()
        refreshTask?.cancel()
        flushTask?.cancel()
        queue.removeAll()
        exposures.removeAll()
        snapshot = nil
    }
}
