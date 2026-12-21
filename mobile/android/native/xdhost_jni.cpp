// xdhost_jni.cpp — JNI shim: Kotlin EngineHost -> libxdengine.so (Go c-shared, C ABI v1,
// exported symbols: xd_abi_version, xd_create, xd_call, xd_subscribe, xd_unsubscribe,
// xd_destroy, xd_free, xd_set_host_ops).
//
// Event path: Go engine event goroutine -> OnEngineEvent (C) -> AttachCurrentThread ->
// EngineHost.onNativeEvent(callbackRef, json). The Kotlin side only posts to a Handler and
// never calls back into the engine synchronously.
//
// Host ops path (W-10 increment 3): EngineHost.nativeSetHostOps(handle, AndroidHostOps) fills
// xd_host_ops with C trampolines that call AndroidHostOps.openWrite/closeFile/deleteEntry/
// resolveSecret on the JNIEnv obtained by attaching the calling (possibly Go worker) thread.
// userdata is a global ref kept per handle until nativeDestroy returns.
#include <jni.h>

#include <cstdint>
#include <cstring>
#include <mutex>
#include <string>
#include <unordered_map>
#include <vector>

#include "xd_engine.h"

namespace {

JavaVM* g_vm = nullptr;
jclass g_host_class = nullptr;       // global ref to cn.xdownload.mobile.engine.EngineHost
jmethodID g_on_event_mid = nullptr;  // static void onNativeEvent(long, String)

std::mutex g_mu;
uint64_t g_next_ref = 1;

struct Subscription {
    uint64_t handle;
    uint64_t ticket;
    uint64_t callback_ref;
};

// Active subscriptions (diagnostics; unsubscribe removes matching ticket).
std::vector<Subscription> g_subs;

// --- host ops (xd_host_ops -> Kotlin AndroidHostOps) ----------------------
// Method IDs are resolved once from the AndroidHostOps class in nativeSetHostOps and cached.
// They are only read through HostMethodIds() (brief lock) so registration can never race an
// in-flight callback. Global refs to the Kotlin hostOps object are kept per handle until
// nativeDestroy returns (xd_set_host_ops copies the struct and old userdata may still be used
// by in-flight callbacks after a replacement).
std::mutex g_host_mu;
jmethodID g_open_write_mid = nullptr;
jmethodID g_close_file_mid = nullptr;
jmethodID g_delete_entry_mid = nullptr;
jmethodID g_resolve_secret_mid = nullptr;
std::unordered_map<jlong, std::vector<jobject>> g_host_refs;

struct HostMethodIds {
    jmethodID open_write;
    jmethodID close_file;
    jmethodID delete_entry;
    jmethodID resolve_secret;
};

HostMethodIds GetHostMethodIds() {
    std::lock_guard<std::mutex> lock(g_host_mu);
    return HostMethodIds{g_open_write_mid, g_close_file_mid, g_delete_entry_mid, g_resolve_secret_mid};
}

void ClearPendingException(JNIEnv* env) {
    if (env != nullptr && env->ExceptionCheck()) {
        env->ExceptionClear();
    }
}

// Returns a JNIEnv for the calling thread, attaching it when the thread is a native (Go)
// thread. *attached tells the caller to DetachCurrentThread before returning.
bool ObtainJniEnv(JNIEnv** out_env, bool* attached) {
    *out_env = nullptr;
    *attached = false;
    if (g_vm == nullptr) {
        return false;
    }
    JNIEnv* env = nullptr;
    const jint rc = g_vm->GetEnv(reinterpret_cast<void**>(&env), JNI_VERSION_1_6);
    if (rc == JNI_EDETACHED) {
        if (g_vm->AttachCurrentThread(&env, nullptr) != JNI_OK || env == nullptr) {
            return false;
        }
        *attached = true;
    } else if (rc != JNI_OK || env == nullptr) {
        return false;
    }
    *out_env = env;
    return true;
}

void WriteErr(char* err, size_t errlen, const char* text) {
    if (err == nullptr || errlen == 0) {
        return;
    }
    if (text == nullptr) {
        text = "";
    }
    size_t n = strlen(text);
    if (n >= errlen) {
        n = errlen - 1;
    }
    memcpy(err, text, n);
    err[n] = '\0';
}

// Decode UTF-8 (standard, not modified) into UTF-16 code units.
bool Utf8ToUtf16(const char* src, size_t len, std::u16string* out) {
    size_t i = 0;
    while (i < len) {
        uint32_t cp = 0;
        unsigned char c = static_cast<unsigned char>(src[i]);
        if (c < 0x80) {
            cp = c;
            i += 1;
        } else if ((c & 0xE0) == 0xC0 && i + 1 < len) {
            cp = ((c & 0x1F) << 6) | (static_cast<unsigned char>(src[i + 1]) & 0x3F);
            i += 2;
        } else if ((c & 0xF0) == 0xE0 && i + 2 < len) {
            cp = ((c & 0x0F) << 12) | ((static_cast<unsigned char>(src[i + 1]) & 0x3F) << 6) |
                 (static_cast<unsigned char>(src[i + 2]) & 0x3F);
            i += 3;
        } else if ((c & 0xF8) == 0xF0 && i + 3 < len) {
            cp = ((c & 0x07) << 18) | ((static_cast<unsigned char>(src[i + 1]) & 0x3F) << 12) |
                 ((static_cast<unsigned char>(src[i + 2]) & 0x3F) << 6) |
                 (static_cast<unsigned char>(src[i + 3]) & 0x3F);
            i += 4;
        } else {
            cp = 0xFFFD;
            i += 1;
        }
        if (cp <= 0xFFFF) {
            out->push_back(static_cast<char16_t>(cp));
        } else {
            cp -= 0x10000;
            out->push_back(static_cast<char16_t>(0xD800 + (cp >> 10)));
            out->push_back(static_cast<char16_t>(0xDC00 + (cp & 0x3FF)));
        }
    }
    return true;
}

jstring Utf8ToJString(JNIEnv* env, const char* data, size_t len) {
    if (data == nullptr) {
        return nullptr;
    }
    std::u16string u16;
    Utf8ToUtf16(data, len, &u16);
    return env->NewString(reinterpret_cast<const jchar*>(u16.data()), static_cast<jsize>(u16.size()));
}

jstring Utf8ToJString(JNIEnv* env, const std::string& s) {
    return Utf8ToJString(env, s.data(), s.size());
}

std::string JStringToUtf8(JNIEnv* env, jstring s) {
    if (s == nullptr) {
        return std::string();
    }
    const jsize n = env->GetStringLength(s);
    const jchar* chars = env->GetStringChars(s, nullptr);
    if (chars == nullptr) {
        ClearPendingException(env);
        return std::string();
    }
    std::string out;
    out.reserve(static_cast<size_t>(n));
    size_t i = 0;
    while (i < static_cast<size_t>(n)) {
        uint32_t cp = chars[i];
        if (cp >= 0xD800 && cp <= 0xDBFF && i + 1 < static_cast<size_t>(n)) {
            uint32_t low = chars[i + 1];
            if (low >= 0xDC00 && low <= 0xDFFF) {
                cp = 0x10000 + ((cp - 0xD800) << 10) + (low - 0xDC00);
                i += 1;
            }
        }
        i += 1;
        if (cp < 0x80) {
            out.push_back(static_cast<char>(cp));
        } else if (cp < 0x800) {
            out.push_back(static_cast<char>(0xC0 | (cp >> 6)));
            out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
        } else if (cp < 0x10000) {
            out.push_back(static_cast<char>(0xE0 | (cp >> 12)));
            out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
            out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
        } else {
            out.push_back(static_cast<char>(0xF0 | (cp >> 18)));
            out.push_back(static_cast<char>(0x80 | ((cp >> 12) & 0x3F)));
            out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
            out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
        }
    }
    env->ReleaseStringChars(s, chars);
    return out;
}

// Called from the Go engine event goroutine. Attaches the current thread for the duration of
// the call if needed; the Kotlin callback only enqueues work.
void OnEngineEvent(void* userdata, const char* event_json) {
    if (g_vm == nullptr || g_host_class == nullptr || g_on_event_mid == nullptr || event_json == nullptr) {
        return;
    }
    const jlong callback_ref = static_cast<jlong>(reinterpret_cast<intptr_t>(userdata));
    JNIEnv* env = nullptr;
    bool attached = false;
    jint rc = g_vm->GetEnv(reinterpret_cast<void**>(&env), JNI_VERSION_1_6);
    if (rc == JNI_EDETACHED) {
        if (g_vm->AttachCurrentThread(&env, nullptr) != JNI_OK || env == nullptr) {
            return;
        }
        attached = true;
    } else if (rc != JNI_OK || env == nullptr) {
        return;
    }

    jstring jjson = Utf8ToJString(env, event_json, strlen(event_json));
    if (jjson != nullptr) {
        env->CallStaticVoidMethod(g_host_class, g_on_event_mid, callback_ref, jjson);
        ClearPendingException(env);
        env->DeleteLocalRef(jjson);
    }
    if (attached) {
        g_vm->DetachCurrentThread();
    }
}

// host_ops.userdata is the global ref of the Kotlin AndroidHostOps object. Callbacks may run on
// the task.add thread (open_write/delete_entry/resolve_secret, engine lock held) and on the Go
// publish worker goroutine (close_file); they attach that native thread for the call and
// detach it before returning. No callback calls back into xd_call.

int HostOpenWrite(void* ud, const char* target_ref, const char* rel_path, int64_t size_hint,
                  int* out_fd, char* err, size_t errlen) {
    if (ud == nullptr || out_fd == nullptr || target_ref == nullptr || rel_path == nullptr) {
        WriteErr(err, errlen, "E_INTERNAL: open_write invalid arguments");
        return -1;
    }
    *out_fd = -1;
    const HostMethodIds ids = GetHostMethodIds();
    if (ids.open_write == nullptr) {
        WriteErr(err, errlen, "E_INTERNAL: open_write method id missing");
        return -1;
    }
    JNIEnv* env = nullptr;
    bool attached = false;
    if (!ObtainJniEnv(&env, &attached)) {
        WriteErr(err, errlen, "E_INTERNAL: JNI env unavailable");
        return -1;
    }
    jobject host_ops = static_cast<jobject>(ud);
    jstring j_target = Utf8ToJString(env, target_ref, strlen(target_ref));
    jstring j_rel = Utf8ToJString(env, rel_path, strlen(rel_path));
    int rc = -1;
    if (j_target != nullptr && j_rel != nullptr) {
        const jint value = env->CallIntMethod(
            host_ops, ids.open_write, j_target, j_rel, static_cast<jlong>(size_hint));
        if (env->ExceptionCheck()) {
            env->ExceptionClear();
            WriteErr(err, errlen, "E_INTERNAL: openWrite threw");
        } else if (value >= 0) {
            *out_fd = static_cast<int>(value);
            rc = 0;
        } else {
            // AndroidHostOps.openWrite negative codes -> contract error text parsed by
            // enginefacade.NewHostError ("E_XXX: detail" selects the code, else E_INTERNAL).
            switch (value) {
                case -2:
                    WriteErr(err, errlen, "E_STORAGE_PERMISSION: openWrite denied by MediaStore");
                    break;
                case -3:
                    WriteErr(err, errlen, "E_UNSUPPORTED: openWrite targetRef not supported");
                    break;
                case -4:
                    WriteErr(err, errlen, "E_INVALID: openWrite invalid relPath");
                    break;
                default:
                    WriteErr(err, errlen, "openWrite failed (MediaStore insert/open failed)");
                    break;
            }
        }
    } else {
        WriteErr(err, errlen, "E_INTERNAL: openWrite string allocation failed");
    }
    if (j_target != nullptr) {
        env->DeleteLocalRef(j_target);
    }
    if (j_rel != nullptr) {
        env->DeleteLocalRef(j_rel);
    }
    if (attached) {
        g_vm->DetachCurrentThread();
    }
    return rc;
}

int HostCloseFile(void* ud, const char* target_ref, const char* rel_path, int fd, int commit,
                  int64_t final_size) {
    if (ud == nullptr || target_ref == nullptr || rel_path == nullptr) {
        return -1;
    }
    const HostMethodIds ids = GetHostMethodIds();
    if (ids.close_file == nullptr) {
        return -1;
    }
    JNIEnv* env = nullptr;
    bool attached = false;
    if (!ObtainJniEnv(&env, &attached)) {
        return -1;
    }
    jobject host_ops = static_cast<jobject>(ud);
    jstring j_target = Utf8ToJString(env, target_ref, strlen(target_ref));
    jstring j_rel = Utf8ToJString(env, rel_path, strlen(rel_path));
    jint rc = -1;
    if (j_target != nullptr && j_rel != nullptr) {
        rc = env->CallIntMethod(host_ops, ids.close_file, j_target, j_rel,
                                static_cast<jint>(fd), static_cast<jboolean>(commit != 0),
                                static_cast<jlong>(final_size));
        if (env->ExceptionCheck()) {
            env->ExceptionClear();
            rc = -1;
        }
    }
    if (j_target != nullptr) {
        env->DeleteLocalRef(j_target);
    }
    if (j_rel != nullptr) {
        env->DeleteLocalRef(j_rel);
    }
    if (attached) {
        g_vm->DetachCurrentThread();
    }
    return static_cast<int>(rc);
}

int HostDeleteEntry(void* ud, const char* target_ref, const char* rel_path) {
    if (ud == nullptr || target_ref == nullptr || rel_path == nullptr) {
        return -1;
    }
    const HostMethodIds ids = GetHostMethodIds();
    if (ids.delete_entry == nullptr) {
        return -1;
    }
    JNIEnv* env = nullptr;
    bool attached = false;
    if (!ObtainJniEnv(&env, &attached)) {
        return -1;
    }
    jobject host_ops = static_cast<jobject>(ud);
    jstring j_target = Utf8ToJString(env, target_ref, strlen(target_ref));
    jstring j_rel = Utf8ToJString(env, rel_path, strlen(rel_path));
    jint rc = -1;
    if (j_target != nullptr && j_rel != nullptr) {
        rc = env->CallIntMethod(host_ops, ids.delete_entry, j_target, j_rel);
        if (env->ExceptionCheck()) {
            env->ExceptionClear();
            rc = -1;
        }
    }
    if (j_target != nullptr) {
        env->DeleteLocalRef(j_target);
    }
    if (j_rel != nullptr) {
        env->DeleteLocalRef(j_rel);
    }
    if (attached) {
        g_vm->DetachCurrentThread();
    }
    return static_cast<int>(rc);
}

// resolve_secret return codes (Go: internal/enginefacade/hostops.go HostSecret*):
// 0 ok, 1 not found (E_NOT_FOUND), 2 permission (E_STORAGE_PERMISSION), 3 buffer too small
// (E_LIMIT), other non-zero (4 here) -> E_INTERNAL. A null Kotlin result means "not found".
int HostResolveSecret(void* ud, const char* ref, const char* key, char* out_value,
                      size_t out_len) {
    if (ud == nullptr || ref == nullptr || key == nullptr || out_value == nullptr ||
        out_len == 0) {
        return 4;
    }
    out_value[0] = '\0';
    const HostMethodIds ids = GetHostMethodIds();
    if (ids.resolve_secret == nullptr) {
        return 4;
    }
    JNIEnv* env = nullptr;
    bool attached = false;
    if (!ObtainJniEnv(&env, &attached)) {
        return 4;
    }
    jobject host_ops = static_cast<jobject>(ud);
    jstring j_ref = Utf8ToJString(env, ref, strlen(ref));
    jstring j_key = Utf8ToJString(env, key, strlen(key));
    int rc = 4;
    if (j_ref != nullptr && j_key != nullptr) {
        jstring j_value = static_cast<jstring>(
            env->CallObjectMethod(host_ops, ids.resolve_secret, j_ref, j_key));
        if (env->ExceptionCheck()) {
            env->ExceptionClear();
            rc = 4;
        } else if (j_value == nullptr) {
            rc = 1;
        } else {
            const std::string value = JStringToUtf8(env, j_value);
            env->DeleteLocalRef(j_value);
            if (value.size() + 1 > out_len) {
                rc = 3;
            } else {
                memcpy(out_value, value.data(), value.size());
                out_value[value.size()] = '\0';
                rc = 0;
            }
        }
    }
    if (j_ref != nullptr) {
        env->DeleteLocalRef(j_ref);
    }
    if (j_key != nullptr) {
        env->DeleteLocalRef(j_key);
    }
    if (attached) {
        g_vm->DetachCurrentThread();
    }
    return rc;
}

}  // namespace

extern "C" JNIEXPORT jint JNICALL JNI_OnLoad(JavaVM* vm, void* reserved) {
    (void)reserved;
    g_vm = vm;
    JNIEnv* env = nullptr;
    if (vm->GetEnv(reinterpret_cast<void**>(&env), JNI_VERSION_1_6) != JNI_OK || env == nullptr) {
        return JNI_ERR;
    }
    jclass local = env->FindClass("cn/xdownload/mobile/engine/EngineHost");
    if (local == nullptr) {
        ClearPendingException(env);
        return JNI_ERR;
    }
    g_host_class = reinterpret_cast<jclass>(env->NewGlobalRef(local));
    env->DeleteLocalRef(local);
    if (g_host_class == nullptr) {
        return JNI_ERR;
    }
    g_on_event_mid = env->GetStaticMethodID(g_host_class, "onNativeEvent", "(JLjava/lang/String;)V");
    if (g_on_event_mid == nullptr) {
        ClearPendingException(env);
        return JNI_ERR;
    }
    return JNI_VERSION_1_6;
}

extern "C" JNIEXPORT jint JNICALL
Java_cn_xdownload_mobile_engine_EngineHost_nativeAbiVersion(JNIEnv* env, jobject thiz) {
    (void)env;
    (void)thiz;
    return static_cast<jint>(xd_abi_version());
}

extern "C" JNIEXPORT jlong JNICALL
Java_cn_xdownload_mobile_engine_EngineHost_nativeCreate(JNIEnv* env, jobject thiz, jstring config) {
    (void)thiz;
    if (config == nullptr) {
        return static_cast<jlong>(xd_create(nullptr));
    }
    std::string cfg = JStringToUtf8(env, config);
    return static_cast<jlong>(xd_create(cfg.c_str()));
}

extern "C" JNIEXPORT jstring JNICALL
Java_cn_xdownload_mobile_engine_EngineHost_nativeCall(
    JNIEnv* env, jobject thiz, jlong handle, jstring method, jstring params) {
    (void)thiz;
    std::string m = JStringToUtf8(env, method);
    std::string p = JStringToUtf8(env, params);
    const char* params_arg = params == nullptr ? nullptr : p.c_str();
    char* out = nullptr;
    char* err = nullptr;
    const int32_t rc = xd_call(static_cast<xd_handle>(handle), m.c_str(), params_arg, &out, &err);
    std::string result;
    if (rc == 0 && out != nullptr) {
        result.assign(out);
    } else if (err != nullptr) {
        result.assign(err);
    } else if (out != nullptr) {
        result.assign(out);
    } else {
        result = "{\"v\":1,\"ok\":false,\"error\":{\"code\":\"E_INTERNAL\",\"retryable\":true,\"detail\":\"empty_result\"}}";
    }
    if (out != nullptr) {
        xd_free(out);
    }
    if (err != nullptr) {
        xd_free(err);
    }
    return Utf8ToJString(env, result);
}

extern "C" JNIEXPORT jlong JNICALL
Java_cn_xdownload_mobile_engine_EngineHost_nativeSubscribe(
    JNIEnv* env, jobject thiz, jlong handle, jlong callback_ref) {
    (void)env;
    (void)thiz;
    uint64_t ticket = 0;
    void* userdata = reinterpret_cast<void*>(static_cast<intptr_t>(callback_ref));
    const int32_t rc = xd_subscribe(static_cast<xd_handle>(handle), &OnEngineEvent, userdata, &ticket);
    if (rc != 0) {
        return -1;
    }
    {
        std::lock_guard<std::mutex> lock(g_mu);
        g_subs.push_back(Subscription{static_cast<uint64_t>(handle), ticket,
                                      static_cast<uint64_t>(callback_ref)});
    }
    return static_cast<jlong>(ticket);
}

extern "C" JNIEXPORT jint JNICALL
Java_cn_xdownload_mobile_engine_EngineHost_nativeUnsubscribe(
    JNIEnv* env, jobject thiz, jlong handle, jlong ticket) {
    (void)env;
    (void)thiz;
    const int32_t rc = xd_unsubscribe(static_cast<xd_handle>(handle), static_cast<uint64_t>(ticket));
    {
        std::lock_guard<std::mutex> lock(g_mu);
        for (auto it = g_subs.begin(); it != g_subs.end(); ++it) {
            if (it->ticket == static_cast<uint64_t>(ticket)) {
                g_subs.erase(it);
                break;
            }
        }
    }
    return static_cast<jint>(rc);
}

// Registers the Kotlin AndroidHostOps callbacks for handle (xd_set_host_ops). Caches the
// JavaVM/method IDs on first use and holds a global ref to hostOps until nativeDestroy returns
// (the engine's copied userdata may be used by in-flight callbacks until then).
extern "C" JNIEXPORT jint JNICALL
Java_cn_xdownload_mobile_engine_EngineHost_nativeSetHostOps(
    JNIEnv* env, jobject thiz, jlong handle, jobject host_ops) {
    (void)thiz;
    if (env == nullptr || g_vm == nullptr || handle == 0 || host_ops == nullptr) {
        return -1;
    }
    {
        std::lock_guard<std::mutex> lock(g_host_mu);
        if (g_open_write_mid == nullptr) {
            jclass cls = env->GetObjectClass(host_ops);
            if (cls == nullptr) {
                ClearPendingException(env);
                return -1;
            }
            // L4: check and clear the pending exception after every GetMethodID; a failed lookup
            // must not leave a pending exception for later JNI calls. Cache stays all-or-nothing.
            auto fail = [&]() -> jint {
                env->DeleteLocalRef(cls);
                g_open_write_mid = nullptr;
                g_close_file_mid = nullptr;
                g_delete_entry_mid = nullptr;
                g_resolve_secret_mid = nullptr;
                return -1;
            };
            jmethodID open_write = env->GetMethodID(
                cls, "openWrite", "(Ljava/lang/String;Ljava/lang/String;J)I");
            if (env->ExceptionCheck() || open_write == nullptr) {
                ClearPendingException(env);
                return fail();
            }
            jmethodID close_file = env->GetMethodID(
                cls, "closeFile", "(Ljava/lang/String;Ljava/lang/String;IZJ)I");
            if (env->ExceptionCheck() || close_file == nullptr) {
                ClearPendingException(env);
                return fail();
            }
            jmethodID delete_entry = env->GetMethodID(
                cls, "deleteEntry", "(Ljava/lang/String;Ljava/lang/String;)I");
            if (env->ExceptionCheck() || delete_entry == nullptr) {
                ClearPendingException(env);
                return fail();
            }
            jmethodID resolve_secret = env->GetMethodID(
                cls, "resolveSecret", "(Ljava/lang/String;Ljava/lang/String;)Ljava/lang/String;");
            if (env->ExceptionCheck() || resolve_secret == nullptr) {
                ClearPendingException(env);
                return fail();
            }
            env->DeleteLocalRef(cls);
            g_open_write_mid = open_write;
            g_close_file_mid = close_file;
            g_delete_entry_mid = delete_entry;
            g_resolve_secret_mid = resolve_secret;
        }
    }
    jobject global = env->NewGlobalRef(host_ops);
    if (global == nullptr) {
        ClearPendingException(env);
        return -1;
    }
    xd_host_ops ops;
    memset(&ops, 0, sizeof(ops));
    ops.userdata = global;
    ops.open_write = &HostOpenWrite;
    ops.close_file = &HostCloseFile;
    ops.delete_entry = &HostDeleteEntry;
    ops.resolve_secret = &HostResolveSecret;
    // Do not hold g_host_mu across xd_set_host_ops: an in-flight open_write/delete_entry on the
    // engine lock may be waiting for g_host_mu inside HostMethodIds().
    const int32_t rc = xd_set_host_ops(static_cast<xd_handle>(handle), &ops);
    if (rc != 0) {
        env->DeleteGlobalRef(global);
        return static_cast<jint>(rc);
    }
    {
        std::lock_guard<std::mutex> lock(g_host_mu);
        g_host_refs[static_cast<jlong>(handle)].push_back(global);
    }
    return 0;
}

extern "C" JNIEXPORT void JNICALL
Java_cn_xdownload_mobile_engine_EngineHost_nativeDestroy(JNIEnv* env, jobject thiz, jlong handle) {
    (void)thiz;
    xd_destroy(static_cast<xd_handle>(handle));
    // xd_destroy returns only after in-flight host callbacks finished; release the refs now.
    std::vector<jobject> refs;
    {
        std::lock_guard<std::mutex> lock(g_host_mu);
        auto it = g_host_refs.find(handle);
        if (it != g_host_refs.end()) {
            refs = std::move(it->second);
            g_host_refs.erase(it);
        }
    }
    if (env != nullptr) {
        for (jobject ref : refs) {
            env->DeleteGlobalRef(ref);
        }
    }
}
