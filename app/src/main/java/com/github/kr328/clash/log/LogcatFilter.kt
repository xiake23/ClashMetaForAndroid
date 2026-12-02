package com.github.kr328.clash.log

import android.app.ActivityManager
import android.app.ApplicationExitInfo
import android.content.Context
import android.os.Build
import androidx.annotation.RequiresApi
import com.github.kr328.clash.core.model.LogMessage
import com.github.kr328.clash.design.util.format
import com.github.kr328.clash.service.VpnDiagnostics
import java.io.BufferedWriter
import java.io.Writer
import java.util.*

class LogcatFilter(output: Writer, private val context: Context) : BufferedWriter(output) {
    fun writeHeader(time: Date) {
        appendLine("# Capture on ${time.format(context)}")
    }

    fun writeMessage(message: LogMessage) {
        val time = message.time.format(context, includeDate = false)
        val level = message.level.name

        appendLine(FORMAT.format(time, level, message.message))
    }

    fun writeVpnDiagnostics() {
        appendLine()
        appendLine("# VPN diagnostics at export ${Date().format(context)} (recent history, including events outside capture)")
        val events = VpnDiagnostics.read(context)
        if (events.isEmpty()) appendLine("# No recorded VPN service events")
        for (event in events) appendLine("# $event")
        if (Build.VERSION.SDK_INT >= 30) {
            writeBackgroundExits()
        } else {
            appendLine("# Process exit history requires Android 11 or later")
        }
    }

    @RequiresApi(30)
    private fun writeBackgroundExits() {
        val activity = context.getSystemService(Context.ACTIVITY_SERVICE) as ActivityManager
        val exits = try {
            activity.getHistoricalProcessExitReasons(context.packageName, 0, 0)
                .filter { it.processName == "${context.packageName}:background" }.take(8)
        } catch (e: RuntimeException) {
            appendLine("# Background process exit history unavailable (${e.javaClass.simpleName})")
            return
        }
        if (exits.isEmpty()) appendLine("# No background process exits reported by Android")
        for (exit in exits) {
            val reason = when (exit.reason) {
                ApplicationExitInfo.REASON_CRASH_NATIVE -> "native-crash"
                ApplicationExitInfo.REASON_CRASH -> "crash"
                ApplicationExitInfo.REASON_ANR -> "ANR"
                ApplicationExitInfo.REASON_LOW_MEMORY -> "low-memory"
                ApplicationExitInfo.REASON_SIGNALED -> "signal"
                ApplicationExitInfo.REASON_USER_REQUESTED -> "user-requested"
                ApplicationExitInfo.REASON_USER_STOPPED -> "user-stopped"
                ApplicationExitInfo.REASON_EXIT_SELF -> "self-exit"
                else -> "other"
            }
            appendLine("# ${Date(exit.timestamp).format(context)} pid=${exit.pid} background-exit=$reason(${exit.reason}) status=${exit.status}")
        }
    }

    companion object {
        private const val FORMAT = "%12s %7s: %s"
    }
}
