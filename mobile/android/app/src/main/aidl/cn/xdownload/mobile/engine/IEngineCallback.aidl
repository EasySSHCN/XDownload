package cn.xdownload.mobile.engine;

// oneway: the :engine process never blocks on the UI process while delivering events.
oneway interface IEngineCallback {
    void onEvent(String eventJson);
}
