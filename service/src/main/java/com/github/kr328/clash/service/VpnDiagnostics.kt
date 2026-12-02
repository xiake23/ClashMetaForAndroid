package com.github.kr328.clash.service

import android.content.Context
import android.os.Process
import android.system.Os
import java.io.File
import java.io.FileNotFoundException
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone

object VpnDiagnostics {
    private const val FILE_NAME = "vpn-lifecycle.log"
    private const val LIMIT = 32

    internal enum class Event {
        CREATE, ALREADY_RUNNING, ESTABLISHED, REQUEST_CLOSE, CONFIG_ERROR, RUNTIME_EXCEPTION,
        REVOKE, DESTROY
    }

    /** Oldest first. Readers only open the committed file, including during a service write. */
    fun read(context: Context): List<String> = try {
        lines(context.noBackupFilesDir.resolve(FILE_NAME))
    } catch (_: Exception) {
        emptyList()
    }

    private fun lines(file: File): List<String> = try {
        file.readLines()
    } catch (e: FileNotFoundException) {
        if (file.exists()) throw e else emptyList()
    }

    // Only TunService in :background writes. Serialize its binder, main and coroutine callbacks.
    @Synchronized
    internal fun record(context: Context, event: Event, cause: Exception? = null) {
        try {
            val timestamp = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss.SSS'Z'", Locale.US).apply {
                timeZone = TimeZone.getTimeZone("UTC")
            }.format(Date())
            val detail = if (cause == null) "" else " ${cause.javaClass.name}"
            val entry = "$timestamp pid=${Process.myPid()} ${event.name}$detail"
            val base = context.noBackupFilesDir.resolve(FILE_NAME)
            val entries = lines(base).takeLast(LIMIT - 1) + entry
            val staging = File(base.parentFile, "$FILE_NAME.new")
            staging.outputStream().use {
                it.write(entries.joinToString("\n", postfix = "\n").toByteArray(Charsets.UTF_8))
                it.fd.sync()
            }
            Os.rename(staging.path, base.path)
        } catch (_: Exception) {
            // Diagnostics must never prevent VPN startup or teardown.
        }
    }
}
