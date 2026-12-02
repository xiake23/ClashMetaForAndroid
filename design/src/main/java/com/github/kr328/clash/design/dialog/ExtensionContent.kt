package com.github.kr328.clash.design.dialog

import android.content.Context
import android.graphics.Typeface
import android.text.InputType
import android.view.Gravity
import androidx.annotation.StringRes
import androidx.appcompat.app.AlertDialog
import androidx.core.widget.doAfterTextChanged
import com.github.kr328.clash.design.R
import com.github.kr328.clash.design.databinding.DialogTextFieldBinding
import com.github.kr328.clash.design.util.layoutInflater
import com.github.kr328.clash.design.util.root
import com.google.android.material.dialog.MaterialAlertDialogBuilder
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume

const val MaxExtensionLength = 128 * 1024

enum class ExtensionAction(@StringRes val label: Int) {
    Import(R.string.import_),
    Export(R.string.export),
    Edit(R.string.edit),
}

suspend fun Context.requestExtensionAction(@StringRes title: Int): ExtensionAction? =
    suspendCancellableCoroutine { continuation ->
        val actions = ExtensionAction.values()
        val dialog = MaterialAlertDialogBuilder(this)
            .setTitle(title)
            .setItems(actions.map { getText(it.label) }.toTypedArray()) { _, index ->
                continuation.resume(actions[index])
            }
            .setNegativeButton(R.string.cancel, null)
            .setOnDismissListener { if (continuation.isActive) continuation.resume(null) }
            .show()
        continuation.invokeOnCancellation { dialog.dismiss() }
    }

suspend fun Context.requestExtensionContent(
    @StringRes title: Int,
    script: Boolean,
    initial: String,
    error: String?,
): String? = suspendCancellableCoroutine { continuation ->
    val binding = DialogTextFieldBinding.inflate(layoutInflater, root, false)
    val formatHelp = if (script) R.string.extension_js_help else R.string.extension_yaml_help
    binding.textLayout.hint = if (script) "JavaScript" else "YAML"
    binding.textLayout.helperText = "${getText(formatHelp)}\n${getText(R.string.extension_precedence_hint)}"
    binding.textField.apply {
        inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_MULTI_LINE or
            InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
        typeface = Typeface.MONOSPACE
        gravity = Gravity.TOP or Gravity.START
        minLines = 4
        maxLines = 10
        setText(initial)
    }

    val dialog = MaterialAlertDialogBuilder(this)
        .setTitle(title)
        .setView(binding.root)
        .setPositiveButton(R.string.save) { _, _ ->
            continuation.resume(binding.textField.text.toString())
        }
        .setNegativeButton(R.string.cancel, null)
        .setOnDismissListener { if (continuation.isActive) continuation.resume(null) }
        .show()

    fun validate(saveError: String?) {
        val tooLong = binding.textField.length() > MaxExtensionLength
        binding.textLayout.error = if (tooLong) getText(R.string.extension_too_long) else saveError
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).isEnabled = !tooLong
    }
    validate(error)
    binding.textField.doAfterTextChanged { validate(null) }
    continuation.invokeOnCancellation { dialog.dismiss() }
}
