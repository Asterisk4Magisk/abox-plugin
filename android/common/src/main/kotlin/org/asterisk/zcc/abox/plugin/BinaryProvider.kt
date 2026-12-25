// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package org.asterisk.zcc.abox.plugin

import android.content.ComponentName
import android.content.ContentProvider
import android.content.ContentValues
import android.content.Context
import android.content.pm.PackageManager
import android.content.pm.ProviderInfo
import android.database.Cursor
import android.database.MatrixCursor
import android.net.Uri
import android.os.Bundle
import android.os.ParcelFileDescriptor
import java.io.File
import java.io.FileNotFoundException

/**
 * SagerNet native plugin provider shared by every abox-plugin module.
 * AsteriskBOX only needs the manifest metadata; the query, file and
 * `getExecutable` endpoints keep the plugin usable by other clients of the
 * same contract. The plugin id and executable name come from the provider's
 * own metadata, which each module fills in through manifest placeholders.
 */
class BinaryProvider : ContentProvider() {

    private lateinit var pluginPath: String
    private lateinit var executableName: String

    private val executable: File
        get() = File(checkNotNull(context).applicationInfo.nativeLibraryDir, executableName)

    override fun attachInfo(context: Context, info: ProviderInfo) {
        // Provider metadata is only populated when it is requested explicitly.
        val metadata = context.packageManager
            .getProviderInfo(ComponentName(context, javaClass), PackageManager.GET_META_DATA)
            .metaData
        checkNotNull(metadata) { "missing provider metadata" }
        pluginPath = checkNotNull(metadata.getString(METADATA_ID)) { "missing $METADATA_ID" }
        executableName = checkNotNull(metadata.getString(METADATA_EXECUTABLE)) { "missing $METADATA_EXECUTABLE" }
        super.attachInfo(context, info)
    }

    override fun onCreate(): Boolean = true

    override fun getType(uri: Uri): String = "application/x-elf"

    override fun query(
        uri: Uri,
        projection: Array<out String>?,
        selection: String?,
        selectionArgs: Array<out String>?,
        sortOrder: String?,
    ): Cursor {
        check(selection == null && selectionArgs == null && sortOrder == null)
        val result = MatrixCursor(projection ?: arrayOf(COLUMN_PATH, COLUMN_MODE))
        val base = uri.path.orEmpty().trim('/')
        if (pluginPath.startsWith(base)) {
            result.newRow()
                .add(COLUMN_PATH, pluginPath)
                .add(COLUMN_MODE, EXECUTABLE_MODE)
        }
        return result
    }

    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        check(mode == "r")
        if (uri.path != "/$pluginPath") throw FileNotFoundException()
        return ParcelFileDescriptor.open(executable, ParcelFileDescriptor.MODE_READ_ONLY)
    }

    override fun call(method: String, arg: String?, extras: Bundle?): Bundle? = when (method) {
        METHOD_GET_EXECUTABLE -> Bundle().apply { putString(EXTRA_ENTRY, executable.absolutePath) }
        else -> super.call(method, arg, extras)
    }

    override fun insert(uri: Uri, values: ContentValues?): Uri? = throw UnsupportedOperationException()

    override fun update(uri: Uri, values: ContentValues?, selection: String?, selectionArgs: Array<out String>?): Int =
        throw UnsupportedOperationException()

    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int =
        throw UnsupportedOperationException()

    private companion object {
        const val METADATA_ID = "io.nekohasekai.sagernet.plugin.id"
        const val METADATA_EXECUTABLE = "io.nekohasekai.sagernet.plugin.executable_path"
        const val EXECUTABLE_MODE = 0b111101101
        const val COLUMN_PATH = "path"
        const val COLUMN_MODE = "mode"
        const val METHOD_GET_EXECUTABLE = "sagernet:getExecutable"
        const val EXTRA_ENTRY = "io.nekohasekai.sagernet.plugin.EXTRA_ENTRY"
    }
}
