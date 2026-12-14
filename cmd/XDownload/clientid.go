package main

// loadClientID 返回稳定化的匿名客户端 ID（core/config/client-id）。
var loadClientID func() string
