package cn.xdownload.mobile

import android.app.Application
import android.content.Context
import cn.xdownload.mobile.data.EngineTaskRepository
import cn.xdownload.mobile.data.MockTaskRepository
import cn.xdownload.mobile.data.SettingsRepository
import cn.xdownload.mobile.data.TaskRepository

/**
 * 应用级依赖容器（W-10 第一增量：偏好 + 真实引擎仓库；mock 仓库保留为预览/回退开关）。
 */
class AppContainer(context: Context) {
    val preferences: AppPreferences = AppPreferences.create(context)

    // 本容器也会在 :engine 进程的 Application.onCreate 中构造；真实仓库内部只让主进程绑定服务。
    val taskRepository: TaskRepository =
        if (USE_MOCK_ENGINE) MockTaskRepository() else EngineTaskRepository(context.applicationContext)

    // 设置读写始终走真实引擎（与任务仓库共用 :engine 进程的 settings.get / settings.patch）。
    val settingsRepository: SettingsRepository = SettingsRepository(context.applicationContext)

    companion object {
        /** 预览/回退开关：true 时走 MockTaskRepository（编译期常量，默认走真实引擎）。 */
        const val USE_MOCK_ENGINE = false
    }
}

class XdApp : Application() {
    lateinit var container: AppContainer
        private set

    override fun onCreate() {
        super.onCreate()
        container = AppContainer(this)
    }
}
