import Foundation

extension MastClient {
    /// Only reuse a snapshot for the same user, app and environment.
    public func snapshot(env: String, previous: Mast.FlagSnapshot? = nil) async throws -> Mast.FlagSnapshot {
        let path = try appPath + "/envs/" + segment(env) + "/snapshot"
        var headers = contextHeaders
        if let previous { headers["If-None-Match"] = previous.etag }
        let (data, response) = try await raw("GET", path, auth: .optional, headers: headers)
        if response.statusCode == 304, let previous { return previous }
        return try JSONDecoder().decode(Mast.FlagSnapshot.self, from: data)
    }

    public func ingest(_ batch: Mast.Batch) async throws -> Mast.IngestResult {
        try await request("POST", appPath + "/events", batch, auth: .optional)
    }
}
