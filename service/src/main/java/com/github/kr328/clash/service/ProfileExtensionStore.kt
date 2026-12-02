package com.github.kr328.clash.service

import android.content.Context
import android.util.AtomicFile
import com.github.kr328.clash.core.model.ProfileExtensions
import java.io.FileNotFoundException
import java.io.IOException
import java.util.UUID

/** Private editor inputs, separate from downloaded profiles and their provider directories. */
internal class ProfileExtensionStore(context: Context) {
    private val directory = context.filesDir.resolve("extensions")

    private fun file(uuid: UUID?, script: Boolean): AtomicFile {
        val scope = uuid?.toString() ?: "global"
        return AtomicFile(directory.resolve(scope).resolve(if (script) "script.js" else "merge.yaml"))
    }

    fun read(uuid: UUID?, script: Boolean): String = try {
        file(uuid, script).openRead().bufferedReader().use { it.readText() }
    } catch (_: FileNotFoundException) {
        ""
    }

    fun snapshot(uuid: UUID, name: String) = ProfileExtensions(
        name, read(null, false), read(null, true), read(uuid, false), read(uuid, true)
    )

    fun write(uuid: UUID?, script: Boolean, content: String) {
        val target = file(uuid, script)
        if (content.isBlank()) {
            target.delete()
            if (read(uuid, script).isNotEmpty()) throw IOException("Could not remove extension")
            return
        }
        val stream = target.startWrite()
        try {
            stream.write(content.toByteArray(Charsets.UTF_8))
            target.finishWrite(stream)
        } catch (e: Throwable) {
            target.failWrite(stream)
            throw e
        }
        // AtomicFile can log a failed final rename without throwing. Only reload a durable edit.
        if (read(uuid, script) != content) throw IOException("Could not commit extension")
    }

    fun remove(uuid: UUID) {
        directory.resolve(uuid.toString()).deleteRecursively()
    }
}
