package dev.mygo

import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import org.json.JSONObject
import java.io.File

/**
 * Installs the APK roost downloaded into its cache: checks the "install
 * unknown apps" permission, opens its settings page with this package's URI
 * when it is missing, and otherwise hands a FileProvider content URI to the
 * system package installer.
 */
class AppInstallPlugin : MyGoPlugin {
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "install" -> install(args, reply)
            else -> reply.failure(PluginFailure("NoMethod", method))
        }
    }

    private fun install(args: JSONObject, reply: PluginReply) {
        val path = args.optString("path")
        val file = File(path)
        if (path.isEmpty() || !file.isFile) {
            reply.failure(PluginFailure("MissingFile", path))
            return
        }
        val app = PluginHost.context
        val activity = PluginHost.activity
        val manager = app.packageManager
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !manager.canRequestPackageInstalls()) {
            val intent = Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:" + app.packageName))
            try {
                if (activity != null) {
                    activity.startActivity(intent)
                } else {
                    intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    app.startActivity(intent)
                }
            } catch (e: ActivityNotFoundException) {
                reply.failure(PluginFailure("NoPermissionSettings", e.message ?: ""))
                return
            } catch (e: SecurityException) {
                reply.failure(PluginFailure("NoPermissionSettings", e.message ?: ""))
                return
            }
            reply.failure(PluginFailure("PermissionRequired", ""))
            return
        }
        val uri = try {
            FileProvider.getUriForFile(app, app.packageName + ".mygo.files", file)
        } catch (e: Exception) {
            reply.failure(PluginFailure("Denied", e.message ?: ""))
            return
        }
        val intent = Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(uri, "application/vnd.android.package-archive")
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            clipData = ClipData.newRawUri("apk", uri)
        }
        try {
            if (activity != null) {
                activity.startActivity(intent)
            } else {
                intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                app.startActivity(intent)
            }
        } catch (e: ActivityNotFoundException) {
            reply.failure(PluginFailure("NoInstaller", e.message ?: ""))
            return
        } catch (e: SecurityException) {
            reply.failure(PluginFailure("Denied", e.message ?: ""))
            return
        } catch (e: Exception) {
            reply.failure(PluginFailure("Failed", e.message ?: ""))
            return
        }
        reply.success("started")
    }
}
