package com.github.kr328.clash.service

import android.content.Context
import android.net.Uri
import android.os.ParcelFileDescriptor
import com.github.kr328.clash.common.log.Log
import com.github.kr328.clash.core.Clash
import com.github.kr328.clash.core.model.FetchStatus
import com.github.kr328.clash.core.model.ProfileExtensions
import com.github.kr328.clash.service.data.Imported
import com.github.kr328.clash.service.data.ImportedDao
import com.github.kr328.clash.service.data.Pending
import com.github.kr328.clash.service.data.PendingDao
import com.github.kr328.clash.service.model.Profile
import com.github.kr328.clash.service.remote.IFetchObserver
import com.github.kr328.clash.service.store.ServiceStore
import com.github.kr328.clash.service.util.importedDir
import com.github.kr328.clash.service.util.pendingDir
import com.github.kr328.clash.service.util.processingDir
import com.github.kr328.clash.service.util.sendProfileChanged
import com.github.kr328.clash.service.util.sendOverrideChanged
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.io.File
import java.io.FileNotFoundException
import java.util.*
import java.util.concurrent.TimeUnit

object ProfileProcessor {
    private val profileLock = Mutex()
    private val processLock = Mutex()
    // All native profile operations use processLock because mihomo's age key is process-wide.
    private var loadedAgeKey: String? = null
    private var appliedYaml: Pair<UUID, File>? = null

    private suspend fun <T> withCandidateKey(key: String?, block: suspend () -> T): T {
        Clash.setAgeSecretKey(key?.takeIf { it.isNotBlank() })
        return try {
            block()
        } finally {
            Clash.setAgeSecretKey(loadedAgeKey)
        }
    }

    suspend fun apply(context: Context, uuid: UUID, callback: IFetchObserver? = null) {
        withContext(NonCancellable) {
            processLock.withLock {
                val snapshot = profileLock.withLock {
                    val pending =
                        PendingDao().queryByUUID(uuid) ?: throw IllegalArgumentException("profile $uuid not found")

                    pending.enforceFieldValid()

                    context.processingDir.deleteRecursively()
                    context.processingDir.mkdirs()

                    context.pendingDir.resolve(pending.uuid.toString())
                        .copyRecursively(context.processingDir, overwrite = true)

                    pending
                }

                val force = snapshot.type != Profile.Type.File
                val extensions = ProfileExtensionStore(context).snapshot(snapshot.uuid, snapshot.name)
                val subscriptionInfo = withCandidateKey(snapshot.ageSecretKey) {
                    fetchProfile(context, snapshot.source, force, extensions, callback)
                }

                profileLock.withLock {
                    if (PendingDao().queryByUUID(snapshot.uuid) == snapshot) {
                        context.importedDir.resolve(snapshot.uuid.toString()).deleteRecursively()
                        context.processingDir.copyRecursively(context.importedDir.resolve(snapshot.uuid.toString()))

                        val old = ImportedDao().queryByUUID(snapshot.uuid)
                        val updateInterval = subscriptionInfo?.subUpdateInterval
                            ?.takeIf { old == null && snapshot.interval == 0L }
                            ?: snapshot.interval
                        val new = Imported(
                            snapshot.uuid,
                            snapshot.name,
                            snapshot.type,
                            snapshot.source,
                            updateInterval,
                            subscriptionInfo?.subUpload ?: 0,
                            subscriptionInfo?.subDownload ?: 0,
                            subscriptionInfo?.subTotal ?: 0,
                            subscriptionInfo?.subExpire ?: 0,
                            old?.createdAt ?: System.currentTimeMillis(),
                            ageSecretKey = snapshot.ageSecretKey
                        )
                        if (old != null) {
                            ImportedDao().update(new)
                        } else {
                            ImportedDao().insert(new)
                        }

                        PendingDao().remove(snapshot.uuid)

                        context.pendingDir.resolve(snapshot.uuid.toString()).deleteRecursively()

                        context.sendProfileChanged(snapshot.uuid)
                    }
                }
            }
        }
    }

    suspend fun update(context: Context, uuid: UUID, callback: IFetchObserver?) {
        withContext(NonCancellable) {
            processLock.withLock {
                val snapshot = profileLock.withLock {
                    val imported =
                        ImportedDao().queryByUUID(uuid) ?: throw IllegalArgumentException("profile $uuid not found")

                    context.processingDir.deleteRecursively()
                    context.processingDir.mkdirs()

                    context.importedDir.resolve(imported.uuid.toString())
                        .copyRecursively(context.processingDir, overwrite = true)

                    imported
                }

                val extensions = ProfileExtensionStore(context).snapshot(snapshot.uuid, snapshot.name)
                val subscriptionInfo = withCandidateKey(snapshot.ageSecretKey) {
                    fetchProfile(context, snapshot.source, true, extensions, callback)
                }

                profileLock.withLock {
                    val imported = ImportedDao().queryByUUID(snapshot.uuid)
                    if (imported != null) {
                        context.importedDir.resolve(snapshot.uuid.toString()).deleteRecursively()
                        context.processingDir.copyRecursively(context.importedDir.resolve(snapshot.uuid.toString()))

                        val upload = subscriptionInfo?.subUpload
                        if (upload != null) {
                            ImportedDao().update(
                                imported.copy(
                                    upload = upload,
                                    download = subscriptionInfo.subDownload ?: 0,
                                    total = subscriptionInfo.subTotal ?: 0,
                                    expire = subscriptionInfo.subExpire ?: 0,
                                )
                            )
                        }

                        context.sendProfileChanged(snapshot.uuid)
                    }
                }
            }
        }
    }

    private suspend fun fetchProfile(
        context: Context,
        source: String,
        force: Boolean,
        extensions: ProfileExtensions,
        callback: IFetchObserver?,
    ): FetchStatus? {
        var subscriptionInfo: FetchStatus? = null
        var cb = callback

        Clash.fetchAndValid(context.processingDir, source, force, extensions) {
            if (it.action == FetchStatus.Action.SubscriptionInfo) {
                subscriptionInfo = it
                return@fetchAndValid
            }

            try {
                cb?.updateStatus(it)
            } catch (e: Exception) {
                cb = null

                Log.w("Report fetch status: $e", e)
            }
        }.await()

        return subscriptionInfo
    }

    internal suspend fun load(context: Context, profile: Imported) = processLock.withLock {
        withContext(NonCancellable + Dispatchers.IO) {
            val snapshot = ProfileExtensionStore(context).snapshot(profile.uuid, profile.name)
            val output = context.noBackupFilesDir.resolve("applied-config.yaml")
            withCandidateKey(profile.ageSecretKey) {
                Clash.load(context.importedDir.resolve(profile.uuid.toString()), snapshot, appliedYaml = output).await()
                loadedAgeKey = profile.ageSecretKey?.takeIf { it.isNotBlank() }
                appliedYaml = profile.uuid to output
            }
        }
    }

    internal suspend fun resetRuntime() = processLock.withLock {
        Clash.reset()
        Clash.clearOverride(Clash.OverrideSlot.Session)
        Clash.setAgeSecretKey(null)
        loadedAgeKey = null
        appliedYaml?.second?.delete()
        appliedYaml = null
    }

    internal suspend fun openEffectiveYaml(context: Context, uuid: UUID): ParcelFileDescriptor {
        // withContext may discard a result if the caller is cancelled during dispatch.
        var descriptor: ParcelFileDescriptor? = null
        try {
            return withContext(Dispatchers.IO) {
                openEffectiveDocument(context, uuid).also { descriptor = it }
            }
        } catch (e: Throwable) {
            descriptor?.close()
            throw e
        }
    }

    private suspend fun openEffectiveDocument(context: Context, uuid: UUID): ParcelFileDescriptor =
        processLock.withLock {
            profileLock.withLock lookup@{
                val imported = ImportedDao().queryByUUID(uuid)
                val pending = PendingDao().queryByUUID(uuid)
                if (imported == null && pending == null) throw FileNotFoundException("Profile $uuid not found")

                val running = appliedYaml
                if (running?.first == uuid) {
                    // Scripts can use the time or random values. Return the exact load that succeeded.
                    return@lookup ParcelFileDescriptor.open(running.second, ParcelFileDescriptor.MODE_READ_ONLY)
                }

                val name = pending?.name ?: imported!!.name
                val directory = if (pending != null) context.pendingDir else context.importedDir
                val key = if (pending != null) pending.ageSecretKey else imported!!.ageSecretKey
                val snapshot = ProfileExtensionStore(context).snapshot(uuid, name)
                val preview = File.createTempFile("effective-", ".yaml", context.cacheDir)
                try {
                    withCandidateKey(key) { Clash.writeEffectiveYaml(directory.resolve(uuid.toString()), snapshot, preview) }
                    ParcelFileDescriptor.open(preview, ParcelFileDescriptor.MODE_READ_ONLY)
                } finally {
                    // Android readers keep the inode until their descriptor is closed.
                    preview.delete()
                }
            }
        }

    internal suspend fun readExtension(context: Context, uuid: UUID?, script: Boolean): String =
        withContext(Dispatchers.IO) {
            profileLock.withLock { ProfileExtensionStore(context).read(uuid, script) }
        }

    internal suspend fun copyExtensions(context: Context, source: UUID, target: UUID) {
        withContext(Dispatchers.IO) {
            profileLock.withLock {
                val store = ProfileExtensionStore(context)
                for (script in listOf(false, true)) {
                    store.write(target, script, store.read(source, script))
                }
            }
        }
    }

    internal suspend fun saveExtension(context: Context, uuid: UUID?, script: Boolean, content: String) {
        require(content.length <= 128 * 1024) { "Extension exceeds 128 Ki characters" }
        require('\u0000' !in content) { "Extension contains a NUL character" }
        withContext(NonCancellable + Dispatchers.IO) {
            processLock.withLock {
                profileLock.withLock {
                    val store = ProfileExtensionStore(context)
                    val target = uuid ?: ServiceStore(context).activeProfile
                    val imported = target?.let { ImportedDao().queryByUUID(it) }
                    val pending = uuid?.let { PendingDao().queryByUUID(it) }
                    require(uuid == null || imported != null || pending != null) { "Profile $uuid not found" }

                    val name = imported?.name ?: pending?.name ?: ""
                    try {
                        if (content.isNotBlank()) Clash.validateExtensionSource(content, script)
                        val directory = when {
                            imported != null -> context.importedDir.resolve(imported.uuid.toString())
                            pending != null -> context.pendingDir.resolve(pending.uuid.toString())
                            else -> null
                        }
                        if (target != null && directory != null && directory.resolve("config.yaml").length() > 0) {
                            val previous = store.snapshot(target, name)
                            val candidate = when {
                                uuid == null && script -> previous.copy(globalScript = content)
                                uuid == null -> previous.copy(globalMerge = content)
                                script -> previous.copy(profileScript = content)
                                else -> previous.copy(profileMerge = content)
                            }
                            val key = if (imported != null) imported.ageSecretKey else pending?.ageSecretKey
                            withCandidateKey(key) {
                                Clash.load(directory, candidate, validateOnly = true).await()
                            }
                        }
                    } catch (e: Exception) {
                        val reason = listOfNotNull(name.takeIf { it.isNotBlank() }, e.message)
                            .joinToString(" · ").take(4096)
                        throw IllegalArgumentException(reason, e)
                    }
                    store.write(uuid, script, content)
                    if (uuid == null) context.sendOverrideChanged() else context.sendProfileChanged(uuid)
                }
            }
        }
    }

    suspend fun delete(context: Context, uuid: UUID) {
        withContext(NonCancellable) {
            profileLock.withLock {
                ImportedDao().remove(uuid)
                PendingDao().remove(uuid)

                val pending = context.pendingDir.resolve(uuid.toString())
                val imported = context.importedDir.resolve(uuid.toString())

                pending.deleteRecursively()
                imported.deleteRecursively()
                ProfileExtensionStore(context).remove(uuid)

                context.sendProfileChanged(uuid)
            }
        }
    }

    suspend fun release(context: Context, uuid: UUID): Boolean {
        return withContext(NonCancellable) {
            profileLock.withLock {
                PendingDao().remove(uuid)

                if (!ImportedDao().exists(uuid)) ProfileExtensionStore(context).remove(uuid)
                context.pendingDir.resolve(uuid.toString()).deleteRecursively()
            }
        }
    }

    suspend fun active(context: Context, uuid: UUID) {
        withContext(NonCancellable) {
            profileLock.withLock {
                if (ImportedDao().exists(uuid)) {
                    val store = ServiceStore(context)

                    store.activeProfile = uuid

                    context.sendProfileChanged(uuid)
                }
            }
        }
    }

    internal suspend fun restoreAfterFailedSwitch(context: Context, failed: UUID, previous: UUID) {
        if (previous == failed) return
        profileLock.withLock {
            val store = ServiceStore(context)
            if (store.activeProfile == failed && ImportedDao().exists(previous)) {
                store.activeProfile = previous
                context.sendProfileChanged(previous)
            }
        }
    }

    private fun Pending.enforceFieldValid() {
        val scheme = Uri.parse(source)?.scheme?.lowercase(Locale.getDefault())

        when {
            name.isBlank() -> throw IllegalArgumentException("Empty name")

            source.isEmpty() && type != Profile.Type.File -> throw IllegalArgumentException("Invalid url")

            source.isNotEmpty() && scheme != "https" && scheme != "http" && scheme != "content" -> throw IllegalArgumentException(
                "Unsupported url $source"
            )

            interval != 0L && TimeUnit.MILLISECONDS.toMinutes(interval) < 15 -> throw IllegalArgumentException("Invalid interval")
        }
    }

}
