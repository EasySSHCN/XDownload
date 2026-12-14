package cn.xdownload.mobile

import java.nio.file.InvalidPathException
import java.nio.file.Paths

/**
 * P2-20261211：SAF tree 文档 ID → 文件系统路径的**纯推导**（无 Android 依赖，可 JVM 单测）。
 *
 * 为什么单独抽出来：tree Uri 的 `<卷ID>:<卷内相对路径>` 里相对段是 provider 给的字符串，
 * 历史实现 `"$root/$rel"` 直接拼接，`primary:Download/../../data/...` 这类相对段会穿越到
 * 卷根之外（引擎按裸路径写盘 → 越权写任意公共目录）。规则收敛到此纯函数：
 *  1. `..` 段**归一前**拒绝（normalize 之后 `/a/../b → /b` 已无痕迹，事后判不出来）；
 *  2. 拼接后 `Path.normalize`，并校验结果仍以卷根为前缀（Path.startsWith 按路径元素比较，
 *     `/storage/emulated/0abc` 不会被误判为在 `/storage/emulated/0` 内）；
 *  3. 绝对相对段（多写的 `/`）按相对处理（trim 后仍在卷根内），非法路径字符判失败。
 *
 * 调用方（MainActivity.treeToPath / finishTreePath）只负责挑文案，不做路径判断。
 */
object SafPathMapper {

    /** 拒绝原因（壳侧据此选提示文案；TRAVERSAL 需要单独提示） */
    enum class FailReason {
        /** 卷根为空（docId 缺卷 ID） */
        EMPTY_ROOT,

        /** 路径含非法字符（NUL 等），Path 无法解析 */
        INVALID_PATH,

        /** 相对段含 `..`（路径穿越） */
        TRAVERSAL,

        /** normalize 之后逃出卷根（防御性兜底，正常路径不会命中） */
        ESCAPED_ROOT,
    }

    /** 映射结果：Ok = 引擎可用的绝对路径；Fail = 拒绝原因 + 原始相对段 */
    sealed class Result {
        data class Ok(val path: String) : Result()
        data class Fail(val reason: FailReason, val detail: String) : Result()
    }

    /**
     * 把卷根与 tree 文档 ID 的相对段拼成绝对路径。
     *
     * @param root 卷根绝对路径（如 `/storage/emulated/0`、`/storage/1A2B-3C4D`）
     * @param rel  docId 冒号后的相对段（如 `Download/x`；允许为空 = 卷根本身）
     */
    fun join(root: String, rel: String?): Result {
        val rootText = root.trim()
        if (rootText.isEmpty()) return Result.Fail(FailReason.EMPTY_ROOT, rootText)

        val raw = rel ?: ""
        // 前后空白与多余的分隔符（provider 偶发 `primary:/Download`）先规整；
        // 开头的 `/` 归一为相对段——结果仍受下面的前缀校验约束。
        val trimmed = raw.trim().trim('/')
        val segments = if (trimmed.isEmpty()) {
            emptyList()
        } else {
            trimmed.split('/').filter { it.isNotEmpty() }
        }
        // 关键：任何 `..` 段直接拒绝（含 `.` 混写的 `../`），不看 normalize 结果
        if (segments.any { it == ".." }) return Result.Fail(FailReason.TRAVERSAL, raw)

        val rootPath = try {
            Paths.get(rootText).normalize()
        } catch (e: InvalidPathException) {
            return Result.Fail(FailReason.INVALID_PATH, rootText)
        }
        val joined = try {
            if (segments.isEmpty()) {
                rootPath
            } else {
                rootPath.resolve(segments.joinToString("/")).normalize()
            }
        } catch (e: InvalidPathException) {
            return Result.Fail(FailReason.INVALID_PATH, raw)
        }
        // 兜底：normalize 之后必须仍在卷根内（按路径元素比较，不是字符串前缀）
        if (!joined.startsWith(rootPath)) return Result.Fail(FailReason.ESCAPED_ROOT, raw)
        return Result.Ok(posix(joined))
    }

    /**
     * [path] 是否落在 [root] 之内（含 root 本身）。两侧都先 normalize，
     * `root/../elsewhere` 这类写法归一后即被排除。空串/非法路径一律 false。
     */
    fun isWithin(root: String?, path: String?): Boolean {
        val rootText = root?.trim().orEmpty()
        val pathText = path?.trim().orEmpty()
        if (rootText.isEmpty() || pathText.isEmpty()) return false
        return try {
            Paths.get(pathText).normalize().startsWith(Paths.get(rootText).normalize())
        } catch (e: InvalidPathException) {
            false
        }
    }

    /**
     * 输出统一用 `/`：Android/Linux 的 `File.separatorChar` 本来就是 `/`（无事发生）；
     * 而在**桌面 JVM 上跑单测**时分隔符是 `\`，不折叠的话同一个逻辑在生产与测试里给出两种写法。
     * 引擎只吃 Android 绝对路径，这里不引入平台差异。
     */
    private fun posix(p: java.nio.file.Path): String =
        p.toString().replace(java.io.File.separatorChar, '/')
}
