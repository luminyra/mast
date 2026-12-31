package dev.luminyra.mast

import io.ktor.client.HttpClient
import kotlinx.serialization.json.*

class MastClient(
    baseUrl: String,
    appId: String,
    internal val anonymousId: String? = null,
    platform: String? = null,
    version: String? = null,
    accessToken: suspend () -> String? = { null },
    httpClient: HttpClient = defaultHttpClient(),
) {
    private val http = ServiceHttp(baseUrl, accessToken, httpClient)
    private val path = "/v1/edge/apps/" + segment(appId)
    private val headers = buildMap {
        anonymousId?.let { put("X-Anonymous-Id", it) }
        platform?.let { put("X-Platform", it) }
        version?.let { put("X-Client-Version", it) }
    }

    /** Reuse a snapshot only within the same app, environment and identity. */
    suspend fun snapshot(env: String, previous: FlagSnapshot? = null): FlagSnapshot =
        http.request("GET", path + "/envs/" + segment(env) + "/snapshot",
            auth = Auth.OPTIONAL, headers = headers + if (previous != null)
                mapOf("If-None-Match" to previous.etag) else emptyMap(), previous = previous)

    suspend fun ingest(batch: MastBatch): IngestResult =
        http.request("POST", "$path/events", json(batch), Auth.OPTIONAL)
}
