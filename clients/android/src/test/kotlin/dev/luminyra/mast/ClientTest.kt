package dev.luminyra.mast

import kotlin.test.*
import kotlinx.coroutines.*
import okhttp3.*
import okhttp3.ResponseBody.Companion.toResponseBody

class ClientTest {
    private val base = "https://api.test/gateway"
    private fun mock(handler: (Request) -> Response) = OkHttpClient.Builder()
        .addInterceptor { handler(it.request()) }.build()

    private fun Request.reply(json: String = "{}", status: Int = 200) = Response.Builder()
        .request(this).protocol(Protocol.HTTP_1_1).code(status).message("test")
        .body(json.toResponseBody()).build()

    @Test fun rejectServiceCredentialsBeforeTransport() = runBlocking {
        val client = mock { error("Unexpected transport call") }
        for (token in listOf("sk_test", "ward_sk_test", "till_sk_test", "parley_sk_test", "berth_enroll_x", "my-app_enroll_x", "mk_bad", "a b")) {
            val http = ServiceHttp(base, { token }, client)
            assertFailsWith<IllegalArgumentException> { http.request<Unit>("GET", "/test") }
        }
    }

    @Test fun readErrorDetailsAndBackoff() = runBlocking {
        val client = mock {
            it.reply("""{"message":"slow","details":[{"reason":"LIMIT"}]}""", 429)
                .newBuilder().header("Retry-After", "10").build()
        }
        val http = ServiceHttp(base, { "user" }, client)
        val error = assertFailsWith<HttpError> { http.request<Unit>("GET", "/test") }
        assertEquals(429, error.status)
        assertEquals("LIMIT", error.code)
        assertEquals("10", error.retryAfter)
    }

    @Test fun conditionalSnapshotAndAnonymousEvent() = runBlocking {
        val requests = mutableListOf<Request>()
        val client = MastClient(base, "app", anonymousId = "visitor", httpClient = mock {
            requests += it
            when (requests.size) {
                1 -> it.reply("""{"release_version":12,"flags":{"beta":{"value":true}},"etag":"etag"}""")
                2 -> it.reply("", 304)
                else -> it.reply("""{"accepted":1,"deduplicated":0,"rejected":0,"errors":null}""")
            }
        })
        val first = client.snapshot("prod")
        assertSame(first, client.snapshot("prod", first))
        assertEquals("visitor", requests.first().header("X-Anonymous-Id"))
        assertEquals("etag", requests.last().header("If-None-Match"))
        assertEquals(1L, client.ingest(MastBatch(listOf(MastEvent("view")))).accepted)
        assertTrue(requests.all { it.header("Authorization") == null })
    }

    @Test fun cachedStrictFlagsExposeOnlyUsedVariants() = runBlocking {
        var time = 0L
        val calls = mutableListOf<Request>()
        val client = MastClient(base, "app", "visitor", httpClient = mock {
            calls += it
            when (calls.size) {
                1 -> it.reply("""{"release_version":1,"etag":"first","flags":{"experiment":{"value":true,"variant":"A"},"wrong":{"value":"true","variant":"B"},"n":{"value":5}}}""")
                2 -> it.reply("", 304)
                3 -> it.reply("{}", 503)
                else -> it.reply("{}", 401)
            }
        })
        val session = MastSession(client, "prod", ttlMs = 10, exposureIntervalMs = 50, nowMs = { time })
        assertTrue(List(12) { async { session.boolean("experiment") } }.awaitAll().all { it })
        assertFalse(session.boolean("wrong"))
        assertEquals(5L, session.long("n"))
        assertEquals(5.0, session.double("n"))
        assertEquals("fallback", session.string("n", "fallback"))
        assertEquals(1, calls.size)
        assertEquals(1, session.pending)
        time = 51L
        assertTrue(session.boolean("experiment"))
        assertEquals(2, session.pending)
        assertEquals("first", calls[1].header("If-None-Match"))
        time = 62L
        assertTrue(session.boolean("experiment"))
        assertFailsWith<HttpError> { session.boolean("experiment") }
        Unit
    }

    @Test fun retryKeepsIdsAndPartialResultDrainsBatch() = runBlocking {
        val bodies = mutableListOf<String>()
        val client = MastClient(base, "app", "visitor", httpClient = mock { req ->
            bodies += okio.Buffer().also { req.body!!.writeTo(it) }.readUtf8()
            if (bodies.size == 1) req.reply("{}", 503)
            else req.reply("""{"accepted":1,"deduplicated":0,"rejected":1}""")
        })
        val session = MastSession(client, "prod", capacity = 2)
        assertTrue(session.track("view"))
        assertTrue(session.track("click"))
        assertFalse(session.track("overflow"))
        assertEquals(1L, session.dropped)
        assertFailsWith<HttpError> { session.flush() }
        assertEquals(2, session.pending)
        val sent = List(3) { async { session.flush() } }.awaitAll().filterNotNull().single()
        assertEquals(1L, sent.rejected)
        assertEquals(0, session.pending)
        assertEquals(bodies.first(), bodies.last())
        assertContains(bodies.first(), "\"anonymous_id\":\"visitor\"")
        assertContains(bodies.first(), "\"event_id\"")
    }
}
