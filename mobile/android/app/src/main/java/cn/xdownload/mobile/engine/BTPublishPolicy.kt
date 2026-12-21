package cn.xdownload.mobile.engine

/**
 * S2b2（W-13 v2）：BT 多文件任务在宿主目标下的发布路由（纯策略，无 Android
 * framework 依赖，JVM 单测锁定降级分支）。
 *
 * 背景（设计文档《XDownload手机端完全重构开发与设计方案.md》§6.1 + W-13 v2
 * S2b2 设计）：BT 多文件任务在引擎私有 staging 目录写齐后逐文件发布；SAF 树
 * URI 对多文件目录没有原子提交能力（逐文件 createDocument + openFileDescriptor，
 * 无目录事务），因此按明确降级策略路由：
 *
 *  1. `mediastore:downloads`：每文件一条 MediaStore 记录，RELATIVE_PATH 直接
 *     支持 `Download/XDownload/<任务名>/<种子相对路径>/` 子目录（IS_PENDING
 *     逐文件提交）→ [Route.MEDIASTORE_RELATIVE]。
 *  2. `saf:` + 多文件：SAF 无目录事务 → **降级**：MediaStore 相对路径优先
 *     （API 29+ 可用即走公共 Downloads 子目录，文件管理器可见性更好、无 SAF
 *     树授权失效风险）；MediaStore 不可用（API < 29 或 provider 异常降级面）
 *     → 私有目录回退 [Route.PRIVATE_FALLBACK]（文件保留在应用私有目录，
 *     任务面以 degraded 提示，可重新导出）。
 *  3. `saf:` + 单文件：无原子性诉求，保持既有逐文件 SAF 路径
 *     [Route.SAF_PER_FILE]。
 *  4. `private`：引擎自己落盘，壳不参与发布 [Route.ENGINE_PRIVATE]。
 *
 * 引擎侧（Go facade publishHostDir）保证失败时私有 staging 完整保留
 * （E_STORAGE_COMMIT + engine.warning），本策略只决定"发布到哪个宿主目标"。
 */
internal object BTPublishPolicy {

    enum class Route {
        /** 每文件一条 MediaStore Downloads 记录（RELATIVE_PATH 子目录，IS_PENDING 提交）。 */
        MEDIASTORE_RELATIVE,
        /** 逐文件 SAF createDocument/openFileDescriptor（无跨文件原子性）。 */
        SAF_PER_FILE,
        /** 私有目录回退：保留在应用私有目录，任务面 degraded 提示，可重新导出。 */
        PRIVATE_FALLBACK,
        /** 引擎私有落盘，壳不参与发布。 */
        ENGINE_PRIVATE,
    }

    /**
     * @param targetRef 任务 targetRef（引擎 task.add options.targetRef）
     * @param fileCount 该 BT 任务的文件数（元数据就绪后已知；单文件种子 = 1）
     * @param mediaStoreAvailable MediaStore.Downloads 相对路径能力可用
     *        （API 29+ / provider 正常；调用方探测后传入，纯函数不做框架判定）
     */
    fun route(targetRef: String, fileCount: Int, mediaStoreAvailable: Boolean): Route =
        when (HostTargetRouting.classify(targetRef)) {
            HostTargetKind.MEDIASTORE_DOWNLOADS -> Route.MEDIASTORE_RELATIVE
            HostTargetKind.PRIVATE -> Route.ENGINE_PRIVATE
            HostTargetKind.SAF_TREE ->
                if (fileCount > 1) {
                    if (mediaStoreAvailable) Route.MEDIASTORE_RELATIVE else Route.PRIVATE_FALLBACK
                } else {
                    Route.SAF_PER_FILE
                }
            HostTargetKind.UNSUPPORTED -> Route.PRIVATE_FALLBACK
        }
}
