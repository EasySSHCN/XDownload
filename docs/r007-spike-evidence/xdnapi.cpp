#include "napi/native_api.h"

static napi_value XdPing(napi_env env, napi_callback_info info) {
    napi_value ret = nullptr;
    napi_create_string_utf8(env, "pong", NAPI_AUTO_LENGTH, &ret);
    return ret;
}

static napi_value Init(napi_env env, napi_value exports) {
    napi_property_descriptor desc[] = {
        {"ping", nullptr, XdPing, nullptr, nullptr, nullptr, napi_default, nullptr},
    };
    napi_define_properties(env, exports, 1, desc);
    return exports;
}

static napi_module g_xdnapi_module = {
    NAPI_MODULE_VERSION, 0, nullptr, Init, "xdnapi", nullptr, {0},
};

extern "C" __attribute__((constructor)) void XdNapiRegister(void) {
    napi_module_register(&g_xdnapi_module);
}
