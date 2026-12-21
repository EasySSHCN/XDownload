package cn.xdownload.mobile.engine;

import cn.xdownload.mobile.engine.IEngineCallback;

// Minimal bridge to the :engine process. call() returns the JSON response envelope
// ({"v":1,"ok":true,"result":{...}} or {"v":1,"ok":false,"error":{...}}).
interface IEngineService {
    String call(String method, String params);
    oneway void registerCallback(IEngineCallback cb);
    oneway void unregisterCallback(IEngineCallback cb);
    // P2 Alpha: UI foreground binding signal (MainActivity.onStart/onStop) for idle-exit policy.
    oneway void setUiVisible(boolean visible);
}
