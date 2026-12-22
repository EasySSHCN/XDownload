package cn.xdownload.mobile.feature.tasks

import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject
import cn.xdownload.mobile.contract.TaskAction
import cn.xdownload.mobile.contract.TaskAddOptions
import cn.xdownload.mobile.contract.TaskAddResult
import cn.xdownload.mobile.contract.TaskKind
import cn.xdownload.mobile.data.EngineException
import cn.xdownload.mobile.data.TaskRepository
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch

/** 一次性 UI 事件：动作结果返回后由界面消费（Snackbar）。 */
sealed interface TasksEvent {
    /** 删除请求的结果确认成功后才发。 */
    data object TaskRemoved : TasksEvent

    /** 动作逐项返回 ok=false 或调用失败；errors 保留 contract ErrorObject 以便按 code 提示。 */
    data class ActionFailed(val errors: List<ErrorObject>) : TasksEvent
}

/**
 * 任务页 ViewModel：持有筛选条件，合并仓库快照 + 引擎就绪/失败态为 TasksUiState。
 * 不持有 Context；协程绑定 viewModelScope。
 */
class TasksViewModel(private val repository: TaskRepository) : ViewModel() {

    private val filter = MutableStateFlow(TaskFilter.ALL)
    private val _events = MutableSharedFlow<TasksEvent>(extraBufferCapacity = 8)
    val events: SharedFlow<TasksEvent> = _events.asSharedFlow()

    /** 任一 task.action 进行中（推进令③④：详情页动作按钮据此统一禁用）。 */
    private val _actionBusy = MutableStateFlow(false)
    val actionBusy: StateFlow<Boolean> = _actionBusy.asStateFlow()

    val uiState: StateFlow<TasksUiState> = combine(
        repository.observeTasks(),
        filter,
        repository.observeEngineReady(),
        repository.observeEngineError(),
        repository.observeEngineDegraded(),
    ) { tasks, activeFilter, ready, failed, degraded ->
        // 首轮同步完成或明确失败后才脱离加载态；失败由 syncFailed 驱动错误态。
        reduceTasks(
            tasks = tasks,
            filter = activeFilter,
            loaded = ready || failed,
            syncFailed = failed,
            engineDegraded = degraded,
        )
    }.stateIn(
        scope = viewModelScope,
        started = SharingStarted.WhileSubscribed(5_000L),
        initialValue = TasksUiState(loaded = false),
    )

    fun setFilter(value: TaskFilter) {
        filter.value = value
    }

    fun retryConnect() {
        repository.retryConnect()
    }

    /** A-LC-4：degraded 横幅「恢复」——清零重启计数并重绑 :engine。 */
    fun recoverEngine() {
        repository.recoverEngine()
    }

    suspend fun addTasks(
        urls: List<String>,
        options: TaskAddOptions? = null,
        urlKind: TaskKind? = null,
    ): TaskAddResult = repository.addTasks(urls, options, urlKind)

    fun pause(id: String) {
        runAction(listOf(id), TaskAction.PAUSE)
    }

    fun resume(id: String) {
        runAction(listOf(id), TaskAction.RESUME)
    }

    /** 「重试」= 契约 v2 task.action retry（V2_TASK_ACTIONS 路由面）；v1 无 retry，勿再映射 resume。 */
    fun retry(id: String) {
        runAction(listOf(id), retryTaskAction())
    }

    fun remove(id: String) {
        runAction(listOf(id), TaskAction.REMOVE)
    }

    /** v2 S2b2 遗留项：BT/magnet 目录发布失败后重试发布（engine 侧校验资格，失败经 TaskErrorText 呈现）。 */
    fun retryPublish(id: String) {
        runAction(listOf(id), TaskAction.RE_TRIGGER_PUBLISH)
    }

    private fun runAction(ids: List<String>, action: TaskAction) {
        viewModelScope.launch {
            _actionBusy.value = true
            try {
                val result = repository.performAction(ids, action)
                val failed = result.results.filter { !it.ok }.map { item ->
                    item.error ?: ErrorObject(
                        code = ErrorCode.E_INTERNAL,
                        retryable = true,
                        detail = "task.action ${action.wire} item failed without error",
                    )
                }
                if (failed.isNotEmpty()) {
                    _events.emit(TasksEvent.ActionFailed(failed))
                } else if (action == TaskAction.REMOVE && result.results.any { it.ok }) {
                    // 只有引擎确认删除成功后才提示。
                    _events.emit(TasksEvent.TaskRemoved)
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: EngineException) {
                _events.emit(TasksEvent.ActionFailed(listOf(e.error)))
            } catch (t: Throwable) {
                _events.emit(
                    TasksEvent.ActionFailed(
                        listOf(
                            ErrorObject(
                                code = ErrorCode.E_INTERNAL,
                                retryable = true,
                                detail = "${t.javaClass.simpleName}: ${t.message}",
                            ),
                        ),
                    ),
                )
            } finally {
                _actionBusy.value = false
            }
        }
    }

    companion object {
        /**
         * UI「重试」按钮的契约动作：v2 task.action retry（bt-e2e-r3 附带发现①修复）。
         * 历史缺陷：曾映射 TaskAction.RESUME（wire="resume"）→ EngineCallRouter 判 v1，
         * 与「action∈{retry,retrigger_publish} 走 v2 信封」的路由清单口径背离。
         * 单独抽纯函数供 JVM 单测锁定映射，防同类回归。
         */
        fun retryTaskAction(): TaskAction = TaskAction.RETRY

        fun factory(repository: TaskRepository): ViewModelProvider.Factory = viewModelFactory {
            initializer { TasksViewModel(repository) }
        }
    }
}
