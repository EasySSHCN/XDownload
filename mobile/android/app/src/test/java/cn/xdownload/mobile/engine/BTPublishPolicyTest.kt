package cn.xdownload.mobile.engine

import org.junit.Assert.assertEquals
import org.junit.Test

/** S2b2：BT 多文件发布路由的降级分支（纯策略 JVM 单测）。 */
class BTPublishPolicyTest {

    @Test
    fun mediastoreTargetAlwaysUsesRelativePath() {
        assertEquals(
            BTPublishPolicy.Route.MEDIASTORE_RELATIVE,
            BTPublishPolicy.route("mediastore:downloads", 1, true),
        )
        assertEquals(
            BTPublishPolicy.Route.MEDIASTORE_RELATIVE,
            BTPublishPolicy.route("mediastore:downloads", 12, false),
        )
    }

    @Test
    fun safMultiFileDowngradesToMediastoreWhenAvailable() {
        assertEquals(
            BTPublishPolicy.Route.MEDIASTORE_RELATIVE,
            BTPublishPolicy.route("saf:content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload", 5, true),
        )
    }

    @Test
    fun safMultiFileFallsBackToPrivateWithoutMediastore() {
        assertEquals(
            BTPublishPolicy.Route.PRIVATE_FALLBACK,
            BTPublishPolicy.route("saf:content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload", 5, false),
        )
    }

    @Test
    fun safSingleFileKeepsPerFilePath() {
        assertEquals(
            BTPublishPolicy.Route.SAF_PER_FILE,
            BTPublishPolicy.route("saf:content://com.android.externalstorage.documents/tree/primary%3ADownload", 1, true),
        )
        assertEquals(
            BTPublishPolicy.Route.SAF_PER_FILE,
            BTPublishPolicy.route("saf:content://com.android.externalstorage.documents/tree/primary%3ADownload", 1, false),
        )
    }

    @Test
    fun privateTargetIsEngineSide() {
        assertEquals(
            BTPublishPolicy.Route.ENGINE_PRIVATE,
            BTPublishPolicy.route("private", 8, true),
        )
    }

    @Test
    fun unsupportedTargetFallsBackToPrivate() {
        assertEquals(
            BTPublishPolicy.Route.PRIVATE_FALLBACK,
            BTPublishPolicy.route("bogus:foo", 3, true),
        )
    }

    @Test
    fun zeroFileCountTreatedAsSingleFileSaf() {
        // 元数据未就绪（fileCount=0）不触发降级，保持既有单文件口径。
        assertEquals(
            BTPublishPolicy.Route.SAF_PER_FILE,
            BTPublishPolicy.route("saf:content://a/tree/x", 0, true),
        )
    }
}
