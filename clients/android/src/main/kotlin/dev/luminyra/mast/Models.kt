package dev.luminyra.mast

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.*

@Serializable
data class FlagSnapshot(
    @SerialName("release_version") val releaseVersion: Long,
    val etag: String,
    val flags: Map<String, Flag>,
) {
    override fun toString(): String = "FlagSnapshot([redacted])"
}

@Serializable
data class MastEvent(
    val name: String,
    @SerialName("event_id") val eventId: String? = null,
    val env: String? = null,
    @SerialName("subject_id") val subjectId: String? = null,
    @SerialName("anonymous_id") val anonymousId: String? = null,
    @SerialName("org_id") val orgId: String? = null,
    val source: String? = null,
    val value: Double? = null,
    val properties: JsonObject? = null,
    @SerialName("occurred_at") val occurredAt: String? = null,
) {
    override fun toString(): String = "MastEvent([redacted])"
}

@Serializable
data class IngestResult(
    val accepted: Long,
    val deduplicated: Long,
    val rejected: Long,
    val errors: List<String>? = null,
) {
    override fun toString(): String = "IngestResult([redacted])"
}

@Serializable
data class Flag(
    val value: JsonElement,
    val variant: String? = null,
) {
    override fun toString(): String = "Flag([redacted])"
}

@Serializable
data class MastBatch(
    val events: List<MastEvent>,
    @SerialName("sent_at") val sentAt: String? = null,
) {
    override fun toString(): String = "MastBatch([redacted])"
}
