package cn.xdownload.mobile.feature.settings

import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory
import cn.xdownload.mobile.contract.ConflictPolicy
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject
import cn.xdownload.mobile.contract.SettingKey
import cn.xdownload.mobile.contract.SettingsPatch
import cn.xdownload.mobile.contract.SettingsValues
import cn.xdownload.mobile.data.EngineException
import cn.xdownload.mobile.data.SettingsRepository
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/** 一次性反馈事件：由设置页消费为 Snackbar，并在失败/重拉后触发输入框回滚。 */
sealed interface SettingsEvent {
    data object Saved : SettingsEvent
    data class SaveFailed(val error: ErrorObject) : SettingsEvent
    data object ReloadedAfterConflict : SettingsEvent
}

/** 下载设置页状态：values/rev 仅在引擎确认后推进；提交期间暂存乐观值用于回滚。 */
data class SettingsUiState(
    val loading: Boolean = false,
    val values: SettingsValues? = null,
    val rev: Long? = null,
    val loadError: ErrorObject? = null,
    val savingKey: SettingKey? = null,
) {
    val saving: Boolean get() = savingKey != null
}

/**
 * 引擎设置页 ViewModel：加载 settings.get，提交 settings.patch（成功更新、失败回滚）。
 * E_CONFLICT 时先重拉最新 rev/values 再提示用户确认，避免用旧 rev 连续失败。
 */
class SettingsViewModel(private val repository: SettingsRepository) : ViewModel() {

    private val _uiState = MutableStateFlow(SettingsUiState())
    val uiState: StateFlow<SettingsUiState> = _uiState.asStateFlow()

    private val _events = MutableSharedFlow<SettingsEvent>(extraBufferCapacity = 8)
    val events: SharedFlow<SettingsEvent> = _events.asSharedFlow()

    private var loadJob: Job? = null

    fun load(force: Boolean = false) {
        val current = _uiState.value
        if (current.loading || current.saving || loadJob?.isActive == true) return
        if (!force && current.values != null) return
        loadJob = viewModelScope.launch {
            _uiState.update { it.copy(loading = true, loadError = null) }
            try {
                val result = repository.load()
                _uiState.update {
                    it.copy(
                        loading = false,
                        values = result.values,
                        rev = result.rev,
                        loadError = null,
                    )
                }
            } catch (e: CancellationException) {
                throw e
            } catch (t: Throwable) {
                _uiState.update { it.copy(loading = false, loadError = toError(t)) }
            }
        }
    }

    fun retryLoad() = load(force = true)

    /** Changes the default save location; the engine validates host target support. */
    fun setDefaultTargetRef(value: String) {
        if (!validTargetChoice(value)) return
        val current = _uiState.value.values ?: return
        if (current.defaultTargetRef != value) {
            submit(SettingsPatch(defaultTargetRef = value), SettingKey.DEFAULT_TARGET_REF)
        }
    }

    /** Applies a normalized relative directory; returns false when local validation rejects it. */
    fun updateDefaultRelDir(raw: String): Boolean {
        val normalized = normalizeRelDir(raw) ?: return false
        val current = _uiState.value.values ?: return false
        if (normalized != current.defaultRelDir) {
            submit(SettingsPatch(defaultRelDir = normalized), SettingKey.DEFAULT_REL_DIR)
        }
        return true
    }

    fun setConflict(policy: ConflictPolicy) {
        val current = _uiState.value.values ?: return
        if (current.conflict != policy) submit(SettingsPatch(conflict = policy), SettingKey.CONFLICT)
    }

    fun setMaxConcurrent(value: Long) {
        if (value < 1 || value > 16) return
        val current = _uiState.value.values ?: return
        if (current.maxConcurrent != value) {
            submit(SettingsPatch(maxConcurrent = value), SettingKey.MAX_CONCURRENT)
        }
    }

    fun setConnectionsPerTask(value: Long) {
        if (value < 1 || value > 64) return
        val current = _uiState.value.values ?: return
        if (current.connectionsPerTask != value) {
            submit(SettingsPatch(connectionsPerTask = value), SettingKey.CONNECTIONS_PER_TASK)
        }
    }

    /** Applies a bytes/second limit already converted from the KB/s input. */
    fun setGlobalLimitBps(bps: Long) {
        if (bps < 0 || bps > MAX_SAFE_JSON_INT) return
        val current = _uiState.value.values ?: return
        if (current.globalLimitBps != bps) {
            submit(SettingsPatch(globalLimitBps = bps), SettingKey.GLOBAL_LIMIT_BPS)
        }
    }

    private fun submit(patch: SettingsPatch, key: SettingKey) {
        val state = _uiState.value
        val baseValues = state.values ?: return
        val baseRev = state.rev ?: return
        if (state.saving || state.loading) return

        val optimistic = patch.applyTo(baseValues)
        _uiState.update { it.copy(values = optimistic, savingKey = key, loadError = null) }

        viewModelScope.launch {
            try {
                val result = repository.patch(baseRev, patch)
                _uiState.update {
                    it.copy(
                        values = result.values,
                        rev = result.rev,
                        savingKey = null,
                        loadError = null,
                    )
                }
                _events.emit(SettingsEvent.Saved)
            } catch (e: CancellationException) {
                throw e
            } catch (t: Throwable) {
                val error = toError(t)
                if (error.code == ErrorCode.E_CONFLICT) {
                    reloadAfterConflict(baseValues, baseRev)
                } else {
                    _uiState.update { it.copy(values = baseValues, rev = baseRev, savingKey = null) }
                    _events.emit(SettingsEvent.SaveFailed(error))
                }
            }
        }
    }

    private suspend fun reloadAfterConflict(baseValues: SettingsValues, baseRev: Long) {
        try {
            val fresh = repository.load()
            _uiState.update {
                it.copy(
                    values = fresh.values,
                    rev = fresh.rev,
                    savingKey = null,
                    loadError = null,
                )
            }
            _events.emit(SettingsEvent.ReloadedAfterConflict)
        } catch (e: CancellationException) {
            throw e
        } catch (t: Throwable) {
            _uiState.update { it.copy(values = baseValues, rev = baseRev, savingKey = null) }
            _events.emit(SettingsEvent.SaveFailed(toError(t)))
        }
    }

    private fun toError(t: Throwable): ErrorObject = when (t) {
        is EngineException -> t.error
        else -> ErrorObject(
            ErrorCode.E_INTERNAL,
            true,
            "${t.javaClass.simpleName}: ${t.message}",
        )
    }

    companion object {
        fun factory(repository: SettingsRepository): ViewModelProvider.Factory = viewModelFactory {
            initializer { SettingsViewModel(repository) }
        }
    }
}
