# Mast for Kotlin and Android

Read a feature flag snapshot and send batched analytics events.

## Local integration

This standalone Kotlin/JVM library uses JDK 17 and Kotlin 2.5.0. Add the build in `settings.gradle.kts`, adjusting the path to your checkout.

```kotlin
includeBuild("../mast/sdk/kotlin") { name = "luminyra-mast" }
```

In the application module's `build.gradle.kts`, use the local dependency with Maven Central enabled.

```kotlin
dependencies {
    implementation("dev.luminyra:luminyra-mast:local")
}
```

For Android, OkHttp 5.5.1 requires compile SDK 37 or newer. We tested the following single-module setup with SDK 37.1. If your root project already selects Kotlin 2.5.0, keep that setting. Otherwise, the `apply false` declaration updates the Kotlin compiler used by Android Gradle Plugin 9.5.3 so it can read the SDK's metadata.

```kotlin
plugins {
    id("com.android.application") version "9.5.3"
    kotlin("jvm") version "2.5.0" apply false
}

android {
    compileSdk { version = release(37) { minorApiLevel = 1 } }
    defaultConfig { minSdk = 24 }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}
```

Android apps need `android.permission.INTERNET`. Use the HTTPS endpoint for your deployment. Cleartext is allowed only on loopback. The suspending token provider supplies the current user access token without a Bearer prefix. Never embed service keys in an app.

```kotlin
import dev.luminyra.mast.*

suspend fun example(endpoint: String, token: suspend () -> String?, appId: String, visitor: String, previous: FlagSnapshot? = null): FlagSnapshot {
    val client = MastClient(endpoint, appId, anonymousId = visitor, accessToken = token)
    return client.snapshot("prod", previous)
}
```

Set `anonymousId` to a stable visitor identifier. For anonymous use the token provider may return null. A matching `previous` snapshot enables conditional reads and is returned unchanged on HTTP 304. Keep the cache scoped to the same app, environment, version, platform and identity.
Use `ingest(MastBatch(listOf(MastEvent("view"))))` for an event batch. Check the result before scheduling any retries.

Coroutine cancellation cancels the underlying HTTP call. Catch `HttpError` for service failures and inspect `status`, `code` and `retryAfter`. Other network failures can throw `IOException`. Avoid logging tokens, response details or request bodies. The SDK disables redirects and automatic connection retries. A request takes at most 30 seconds, plus the wait of a long poll. An `OkHttpClient` with a call timeout of its own keeps it.

## Cached evaluation and reporting

Create a fresh `MastSession` for each app, environment and identity. The default TTL is 60 seconds. The next read revalidates the snapshot with its ETag. Temporary I/O errors, HTTP 429 or 5xx can fall back to the previous snapshot. `snapshot(force = true)` bypasses the TTL and propagates errors. `invalidate()` removes the cached value.

```kotlin
val flags = MastSession(client, "prod")
if (flags.boolean("new_ui", default = false)) {
    flags.track("new_ui_opened")
}
val result = flags.flush()
```

`boolean`, `string`, `long`, `double` and `json` return the supplied default on missing or incompatible flags. Reading a matching variant queues a `$mast.exposure` event, deduplicated by flag and variant for one hour by default within the bounded cache.

The in-memory queue defaults to 1,000 events. `track` returns false when full. Monitor `pending` and `dropped`. Each `flush` sends up to 500 events, preserving their IDs on transport failure. Inspect partial results since acknowledged batches leave the queue. For periodic delivery, launch `runReporter()` in an account-owned coroutine. Before changing identities, stop the reporter, flush any remaining events under the original account if needed, and discard the session. Process exit loses pending events.

## Contract

The [models](src/main/kotlin/dev/luminyra/mast/Models.kt) are generated from the [contract](../../sdk/contract/openapi.json), which a Go test compares with the handlers. After editing it, regenerate from the repository root. One [generator](../typescript/tool/generate.mjs) writes all three clients.

```sh
cd sdk/typescript
npm ci
npm run generate
```

Gradle uses the checked-in sources directly and does not require Node.js.

## Tests

From the Luminyra workspace root run `tug dev run -C mast/sdk/kotlin -- gradle test`. Tests use a simulated transport and require no credentials.
