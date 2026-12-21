package cn.xdownload.mobile.feature.settings

import android.Manifest
import android.app.Activity
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import android.util.Log
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.core.app.NotificationManagerCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import cn.xdownload.mobile.NotifPermissionGuidance
import cn.xdownload.mobile.NotifPermissionPolicy
import cn.xdownload.mobile.R
import cn.xdownload.mobile.XdApp
import cn.xdownload.mobile.core.design.XdDivider
import cn.xdownload.mobile.core.design.XdRadius
import cn.xdownload.mobile.core.design.XdSectionHeader
import cn.xdownload.mobile.core.design.XdSettingsRow
import cn.xdownload.mobile.core.design.XdSpacing
import cn.xdownload.mobile.core.design.XdTheme

/**
 * 「通知与后台」设置分组（P2 Alpha 第一增量）：
 *  - 通知权限状态 + 用途说明/开启按钮（Android 13+ 走运行期授权，<13 或永久拒绝走系统通知设置页）；
 *  - 后台下载提示文案（固定口径，不承诺永久后台）；
 *  - 开机续传固定文案（用户打开 App 后才续传；BOOT_COMPLETED 仅投递通知）。
 */
@Composable
fun NotifySettingsContent(modifier: Modifier = Modifier) {
    val context = LocalContext.current
    val xd = XdTheme.colors
    var granted by remember { mutableStateOf(notificationsEnabled(context)) }
    val prefs = (context.applicationContext as XdApp).container.preferences
    val activity = context.findActivity()
    val permissionLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { ok ->
        granted = ok || notificationsEnabled(context)
    }
    val lifecycleOwner = LocalLifecycleOwner.current
    DisposableEffect(lifecycleOwner) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) granted = notificationsEnabled(context)
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }
    // 永久未授予（请求过且系统不再允许说明）或 Android 13 以下 → 引导到系统通知设置，不再弹无效授权框。
    val shouldShowRationale = Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
        activity?.shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS) == true
    val guidance = NotifPermissionPolicy.decide(
        sdkInt = Build.VERSION.SDK_INT,
        granted = granted,
        requestedBefore = prefs.isNotifPermissionRequested(),
        shouldShowRationale = shouldShowRationale,
    )
    val permissionSummary = when (guidance) {
        NotifPermissionGuidance.GRANTED -> R.string.settings_notif_permission_granted
        NotifPermissionGuidance.OPEN_SYSTEM_SETTINGS -> R.string.settings_notif_permission_blocked
        NotifPermissionGuidance.REQUEST -> R.string.settings_notif_permission_denied
    }

    Column(
        modifier = modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(horizontal = XdSpacing.lg),
    ) {
        XdSectionHeader(stringResource(R.string.settings_notif_section_permission))
        Surface(
            modifier = Modifier.fillMaxWidth(),
            shape = RoundedCornerShape(XdRadius.lg),
            color = xd.surface,
            border = BorderStroke(1.dp, xd.divider),
        ) {
            Column {
                XdSettingsRow(
                    title = stringResource(R.string.settings_notif_permission),
                    summary = stringResource(permissionSummary),
                    trailing = {
                        if (granted) {
                            Text(
                                text = stringResource(R.string.settings_notif_granted_badge),
                                style = MaterialTheme.typography.labelLarge,
                                color = xd.accentText,
                            )
                        } else {
                            TextButton(onClick = {
                                when (
                                    NotifPermissionPolicy.decide(
                                        sdkInt = Build.VERSION.SDK_INT,
                                        granted = granted,
                                        requestedBefore = prefs.isNotifPermissionRequested(),
                                        shouldShowRationale = shouldShowRationale,
                                    )
                                ) {
                                    NotifPermissionGuidance.REQUEST -> {
                                        prefs.setNotifPermissionRequested()
                                        permissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
                                    }

                                    NotifPermissionGuidance.OPEN_SYSTEM_SETTINGS -> openNotificationSettings(context)
                                    NotifPermissionGuidance.GRANTED -> granted = notificationsEnabled(context)
                                }
                            }) {
                                Text(
                                    text = stringResource(
                                        if (guidance == NotifPermissionGuidance.OPEN_SYSTEM_SETTINGS) {
                                            R.string.settings_notif_open
                                        } else {
                                            R.string.settings_notif_enable
                                        },
                                    ),
                                    color = xd.primaryText,
                                )
                            }
                        }
                    },
                )
                XdDivider(Modifier.padding(horizontal = XdSpacing.lg))
                XdSettingsRow(
                    title = stringResource(R.string.settings_notif_system),
                    summary = stringResource(R.string.settings_notif_system_desc),
                    trailing = {
                        TextButton(onClick = { openNotificationSettings(context) }) {
                            Text(
                                text = stringResource(R.string.settings_notif_open),
                                color = xd.primaryText,
                            )
                        }
                    },
                )
            }
        }

        Spacer(Modifier.height(XdSpacing.lg))
        XdSectionHeader(stringResource(R.string.settings_notif_section_background))
        Surface(
            modifier = Modifier.fillMaxWidth(),
            shape = RoundedCornerShape(XdRadius.lg),
            color = xd.surface,
            border = BorderStroke(1.dp, xd.divider),
        ) {
            Column {
                XdSettingsRow(
                    title = stringResource(R.string.settings_notif_bg_title),
                    summary = stringResource(R.string.settings_notif_bg_hint),
                )
                XdDivider(Modifier.padding(horizontal = XdSpacing.lg))
                XdSettingsRow(
                    title = stringResource(R.string.m_boot_title),
                    summary = stringResource(R.string.settings_boot_resume_desc),
                )
            }
        }
        Spacer(Modifier.height(XdSpacing.xl))
    }
}

private fun notificationsEnabled(context: Context): Boolean =
    NotificationManagerCompat.from(context).areNotificationsEnabled()

private fun Context.findActivity(): Activity? {
    var current: Context = this
    while (current is ContextWrapper) {
        if (current is Activity) return current
        current = current.baseContext
    }
    return null
}

private fun openNotificationSettings(context: Context) {
    try {
        val intent = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
        } else {
            Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${context.packageName}"))
        }
        context.startActivity(intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
    } catch (t: Throwable) {
        Log.w("XdNotifySettings", "open notification settings failed: ${t.javaClass.simpleName}")
    }
}
