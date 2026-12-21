package cn.xdownload.mobile.data

import cn.xdownload.mobile.contract.ProbeResult
import cn.xdownload.mobile.contract.TaskAction
import cn.xdownload.mobile.contract.TaskActionResult
import cn.xdownload.mobile.contract.TaskAddOptions
import cn.xdownload.mobile.contract.TaskAddResult
import cn.xdownload.mobile.contract.TaskDetail
import cn.xdownload.mobile.contract.TaskKind
import cn.xdownload.mobile.contract.TaskSummary
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flowOf

/**
 * 任务仓库抽象（P1 W-09 第一增量）。
 * 领域模型直接复用契约生成物 `cn.xdownload.mobile.contract.TaskSummary` /
 * `TaskAddOptions` / `TaskActionResult`，保证 mock 返回形状与真实引擎门面同一份 schema 定义
 * （避免桩形状漂移制造假绿）。
 *
 * 页面/ViewModel 只依赖本接口；P2 增量补充了引擎就绪/失败/重试与 UI 绑定信号（默认实现保持 mock 行为）。
 */
interface TaskRepository {
    /** 任务快照流；真实实现应来自事件流（task.upsert / task.removed）驱动的本地状态。 */
    fun observeTasks(): Flow<List<TaskSummary>>

    /**
     * 添加任务（对应契约 task.add）。[urlKind] 非空时为每个 URL 写入 v1 `urls[].kind`
     * （新任务页「强制 HLS」传 HLS；null 表示不传，由引擎按 `.m3u8` 后缀自动识别）。
     */
    suspend fun addTasks(
        urls: List<String>,
        options: TaskAddOptions? = null,
        urlKind: TaskKind? = null,
    ): TaskAddResult

    /** 任务动作（对应契约 task.action：pause / resume / remove / retry）。 */
    suspend fun performAction(
        ids: List<String>,
        action: TaskAction,
        deleteFiles: Boolean? = null,
    ): TaskActionResult

    /**
     * v2 `url.probe`：只读探查（不创建任务、不落盘）；kind 仅建议值。
     * 默认实现抛 UnsupportedOperationException（仅真实仓库支持）。
     */
    suspend fun probeUrl(url: String): ProbeResult =
        throw UnsupportedOperationException("url.probe requires the engine repository")

    /**
     * v2 `task.get` 详情（TaskDetail；include=connections 时含 connectionList）。
     * 默认实现抛 UnsupportedOperationException（仅真实仓库支持）。
     */
    suspend fun fetchTaskDetail(id: String, include: List<String>? = null): TaskDetail =
        throw UnsupportedOperationException("task.get detail requires the engine repository")

    /** 是否支持 1s 进度 tick（仅 mock 调试用）。 */
    fun setTickingEnabled(enabled: Boolean) {}

    /** 首轮 task.list 同步是否完成（false = 加载态/骨架屏）。mock 恒为 true。 */
    fun observeEngineReady(): Flow<Boolean> = flowOf(true)

    /** 首轮同步是否失败（true = 错误态，可重试）。mock 恒为 false。 */
    fun observeEngineError(): Flow<Boolean> = flowOf(false)

    /** 错误态「重试」：重新绑定/重新同步。mock 无需动作。 */
    fun retryConnect() {}

    /** A-LC-4：:engine 连续失联超限后进入 degraded（UI 显示「后台下载已中断，点此恢复」横幅）。 */
    fun observeEngineDegraded(): Flow<Boolean> = flowOf(false)

    /** A-LC-4：用户点按恢复 —— 清零重启计数并重新绑定 :engine。mock 无需动作。 */
    fun recoverEngine() {}

    /** UI 前台绑定信号（MainActivity.onStart/onStop）；真实仓库据此建立/释放与 :engine 的绑定。 */
    fun setUiVisible(visible: Boolean) {}
}
