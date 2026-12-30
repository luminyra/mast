extension Mast {
    public struct FlagSnapshot: Codable, Sendable {
        public var releaseVersion: Int
        public var etag: String
        public var flags: [String: Flag]

        public init(
            releaseVersion: Int,
            etag: String,
            flags: [String: Flag]
        ) {
            self.releaseVersion = releaseVersion
            self.etag = etag
            self.flags = flags
        }

        private enum CodingKeys: String, CodingKey {
            case releaseVersion = "release_version"
            case etag
            case flags
        }
    }

    public struct Event: Codable, Sendable {
        public var name: String
        public var eventId: String?
        public var env: String?
        public var subjectId: String?
        public var anonymousId: String?
        public var orgId: String?
        public var source: String?
        public var value: Double?
        public var properties: [String: JSONValue]?
        public var occurredAt: String?

        public init(
            name: String,
            eventId: String? = nil,
            env: String? = nil,
            subjectId: String? = nil,
            anonymousId: String? = nil,
            orgId: String? = nil,
            source: String? = nil,
            value: Double? = nil,
            properties: [String: JSONValue]? = nil,
            occurredAt: String? = nil
        ) {
            self.name = name
            self.eventId = eventId
            self.env = env
            self.subjectId = subjectId
            self.anonymousId = anonymousId
            self.orgId = orgId
            self.source = source
            self.value = value
            self.properties = properties
            self.occurredAt = occurredAt
        }

        private enum CodingKeys: String, CodingKey {
            case name
            case eventId = "event_id"
            case env
            case subjectId = "subject_id"
            case anonymousId = "anonymous_id"
            case orgId = "org_id"
            case source
            case value
            case properties
            case occurredAt = "occurred_at"
        }
    }

    public struct IngestResult: Codable, Sendable {
        public var accepted: Int
        public var deduplicated: Int
        public var rejected: Int
        public var errors: [String]?

        public init(
            accepted: Int,
            deduplicated: Int,
            rejected: Int,
            errors: [String]? = nil
        ) {
            self.accepted = accepted
            self.deduplicated = deduplicated
            self.rejected = rejected
            self.errors = errors
        }
    }

    public struct Flag: Codable, Sendable {
        public var value: JSONValue
        public var variant: String?

        public init(
            value: JSONValue,
            variant: String? = nil
        ) {
            self.value = value
            self.variant = variant
        }
    }

    public struct Batch: Codable, Sendable {
        public var events: [Event]
        public var sentAt: String?

        public init(
            events: [Event],
            sentAt: String? = nil
        ) {
            self.events = events
            self.sentAt = sentAt
        }

        private enum CodingKeys: String, CodingKey {
            case events
            case sentAt = "sent_at"
        }
    }
}
