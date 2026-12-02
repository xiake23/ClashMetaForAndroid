package com.github.kr328.clash

import android.content.ContentResolver
import androidx.activity.result.contract.ActivityResultContracts
import com.github.kr328.clash.design.Design
import com.github.kr328.clash.design.R
import com.github.kr328.clash.design.dialog.ExtensionAction
import com.github.kr328.clash.design.dialog.MaxExtensionLength
import com.github.kr328.clash.design.dialog.requestExtensionAction
import com.github.kr328.clash.design.dialog.requestExtensionContent
import com.github.kr328.clash.design.ui.ToastDuration
import com.github.kr328.clash.design.util.showExceptionToast
import com.github.kr328.clash.util.withProfile
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.IOException
import java.io.InputStream
import java.io.InputStreamReader
import java.nio.CharBuffer
import java.nio.charset.CharacterCodingException
import java.util.UUID

internal suspend fun BaseActivity<*>.manageExtension(design: Design<*>, uuid: UUID?, script: Boolean) {
    val title = when {
        uuid == null && script -> R.string.extension_global_js
        uuid == null -> R.string.extension_global_yaml
        script -> R.string.extension_subscription_js
        else -> R.string.extension_subscription_yaml
    }
    val action = requestExtensionAction(title) ?: return
    try {
        when (action) {
            ExtensionAction.Import -> {
                val uri = startActivityForResult(ActivityResultContracts.GetContent(), "*/*") ?: return
                require(uri.scheme == ContentResolver.SCHEME_CONTENT) { getString(R.string.unavailable) }
                val content = withContext(Dispatchers.IO) {
                    val input = contentResolver.openInputStream(uri) ?: throw IOException(getString(R.string.unavailable))
                    input.use { it.readExtensionText(getString(R.string.extension_too_long)) }
                }
                withProfile { saveExtension(uuid, script, content.ifBlank { "" }) }
                design.showToast(R.string.extension_imported, ToastDuration.Short)
            }
            ExtensionAction.Export -> {
                val content = withProfile { readExtension(uuid, script) }
                require(content.length <= MaxExtensionLength) { getString(R.string.extension_too_long) }
                val encoded = Charsets.UTF_8.newEncoder().encode(CharBuffer.wrap(content))
                val bytes = ByteArray(encoded.remaining())
                encoded.get(bytes)
                val scope = uuid?.let { "subscription-$it" } ?: "global"
                val filename = if (script) "$scope-script.js" else "$scope-extension.yaml"
                val mime = if (script) "text/javascript" else "application/yaml"
                val uri = startActivityForResult(ActivityResultContracts.CreateDocument(mime), filename) ?: return
                require(uri.scheme == ContentResolver.SCHEME_CONTENT) { getString(R.string.unavailable) }
                withContext(Dispatchers.IO) {
                    val output = contentResolver.openOutputStream(uri, "wt") ?: throw IOException(getString(R.string.unavailable))
                    output.use { it.write(bytes) }
                }
                design.showToast(R.string.file_exported, ToastDuration.Short)
            }
            ExtensionAction.Edit -> design.editExtension(title, uuid, script)
        }
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        val reason = if (e is CharacterCodingException) {
            getString(R.string.extension_invalid_utf8)
        } else {
            e.localizedMessage ?: e.javaClass.simpleName
        }
        val message = when (action) {
            ExtensionAction.Import -> R.string.extension_import_error
            ExtensionAction.Export -> R.string.extension_export_error
            ExtensionAction.Edit -> R.string.extension_load_error
        }
        design.showExceptionToast(getString(message, reason))
    }
}

internal fun InputStream.readExtensionText(tooLong: String): String {
    val reader = InputStreamReader(this, Charsets.UTF_8.newDecoder())
    val chunk = CharArray(4096)
    val result = StringBuilder()
    var first = true
    while (true) {
        val count = reader.read(chunk)
        if (count == -1) return result.toString()
        val start = if (first && chunk[0] == '\uFEFF') 1 else 0
        first = false
        require(result.length + count - start <= MaxExtensionLength) { tooLong }
        result.append(chunk, start, count - start)
    }
}

private suspend fun Design<*>.editExtension(title: Int, uuid: UUID?, script: Boolean) {
    var draft = withProfile { readExtension(uuid, script) }
    var error: String? = null
    while (true) {
        draft = context.requestExtensionContent(title, script, draft, error) ?: return
        try {
            withProfile { saveExtension(uuid, script, draft.ifBlank { "" }) }
            return
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            error = context.getString(R.string.extension_save_error, e.localizedMessage ?: e.javaClass.simpleName)
        }
    }
}
