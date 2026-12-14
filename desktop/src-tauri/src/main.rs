// XDownload v1.0-beta 桌面壳（软件 UI 模式）：
// 原生窗口(WebView2) → 加载引擎 WebUI → 标题栏主题联动(150ms) → 关 X 全退。
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use std::process::{Child, Command, Stdio};
use std::sync::Mutex;
use tauri::Manager;

struct Core {
    child: Mutex<Option<Child>>,
}

// 窗口状态记忆（大小/位置/最大化）
#[derive(serde::Serialize, serde::Deserialize)]
struct WinState {
    x: i32,
    y: i32,
    w: u32,
    h: u32,
    max: bool,
}

fn exe_dir() -> std::path::PathBuf {
    std::env::current_exe()
        .map(|p| p.parent().unwrap().to_path_buf())
        .unwrap_or_default()
}

fn state_path() -> std::path::PathBuf {
    exe_dir().join("window-state.json")
}

fn load_win_state() -> Option<WinState> {
    let s = std::fs::read_to_string(state_path()).ok()?;
    serde_json::from_str(&s).ok()
}

fn save_win_state(w: &tauri::WebviewWindow) {
    let pos = w.outer_position().ok();
    let size = w.outer_size().ok();
    let max = w.is_maximized().unwrap_or(false);
    if let (Some(pos), Some(size)) = (pos, size) {
        let st = WinState { x: pos.x, y: pos.y, w: size.width, h: size.height, max };
        if let Ok(json) = serde_json::to_string(&st) {
            let _ = std::fs::write(state_path(), json);
        }
    }
}

impl Core {
    fn spawn(&self, exe_dir: &std::path::Path, token: &str) -> Result<(), String> {
        let dir = exe_dir.join("core");
        std::fs::create_dir_all(&dir).map_err(|e| e.to_string())?;
        let core = dir.join("xdownload-core.exe");
        let embedded = include_bytes!("../binaries/xdownload-core.exe");
        // 每次启动强制重写（仅 22MB；防止旧核心因“同尺寸”而不被更新）
        std::fs::write(&core, embedded).map_err(|e| e.to_string())?;
        let mut c = Command::new(&core)
            .args(["--headless", "--rpc-port", "16800", "--portable", "--rpc-token", token])
            .current_dir(exe_dir)
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
            .map_err(|e| format!("spawn core: {e}"))?;
        *self.child.lock().unwrap() = Some(c);
        Ok(())
    }

    fn kill(&self) {
        if let Some(mut c) = self.child.lock().unwrap().take() {
            let _ = c.kill();
        }
    }
}

fn open_path_win(p: &str) {
    use std::os::windows::process::CommandExt;
    Command::new("cmd")
        .args(["/C", "start", "", p])
        .creation_flags(0x0800_0000)
        .spawn()
        .ok();
}

fn main() {
    let token = {
        use std::time::{SystemTime, UNIX_EPOCH};
        let nanos = SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos();
        format!("{nanos:032x}")
    };

    let app = tauri::Builder::default()
        .plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| {
            if let Some(w) = app.get_webview_window("main") {
                let _ = w.set_focus();
            }
        }))
        .setup(move |app| {
            let exe_dir = exe_dir();
            std::fs::create_dir_all(exe_dir.join("webview2-data")).ok();
            let core = Core { child: Mutex::new(None) };
            core.spawn(&exe_dir, &token)?;
            app.manage(core);

            // WebView2 数据目录
            let wv_dir = exe_dir.join("webview2-data");
            std::fs::create_dir_all(&wv_dir).ok();

            // 等待引擎就绪（最多 15s）
            let mut url = format!("http://127.0.0.1:16800/ui/?token={}", token);
            for _ in 0..30 {
                if std::net::TcpStream::connect("127.0.0.1:16800").is_ok() {
                    break;
                }
                std::thread::sleep(std::time::Duration::from_millis(500));
            }

            // 窗口状态记忆：恢复上次关闭时的大小/位置/最大化
            let saved = load_win_state();
            let mut builder = tauri::WebviewWindowBuilder::new(
                app,
                "main",
                tauri::WebviewUrl::External(url.parse().map_err(|e| format!("url: {e}"))?),
            )
            .title("XDownload")
            .min_inner_size(900.0, 600.0)
            .data_directory(wv_dir)
            .decorations(false); // 自定义标题栏（含圆角版本徽章）
            if let Some(st) = saved {
                if st.w >= 500 && st.h >= 400 {
                    builder = builder.inner_size(st.w as f64, st.h as f64).position(st.x as f64, st.y as f64);
                    if st.max {
                        builder = builder.maximized(true);
                    }
                }
            } else {
                builder = builder.inner_size(932.0, 616.0); // 默认尺寸=实测窗口 932x616
            }
            let win = builder
                // 外部链接（如官网 XDownload.CN）→ 系统默认浏览器打开
                .on_navigation(move |nav_url| {
                    let u = nav_url.to_string();
                    if u.starts_with("http://127.0.0.1:16800") || u.starts_with("http://localhost:16800") {
                        return true; // 引擎页面，允许
                    }
                    open_path_win(&u);
                    false // 拦截，不在窗口内跳转
                })
                .build()?;
            let _ = &win;

            // 标题栏主题联动：监听 core\config\ui-theme.txt（150ms）
            let theme_file = exe_dir.join("core").join("config").join("ui-theme.txt");
            let handle = app.handle().clone();
            std::thread::spawn(move || {
                let mut last = String::new();
                loop {
                    if let Ok(s) = std::fs::read_to_string(&theme_file) {
                        let t = s.trim().to_string();
                        if !t.is_empty() && t != last {
                            last = t.clone();
                            if let Some(w) = handle.get_webview_window("main") {
                                use tauri::Theme;
                                let theme = match t.as_str() {
                                    "light" => Some(Theme::Light),
                                    "dark" => Some(Theme::Dark),
                                    _ => None,
                                };
                                let _ = w.set_theme(theme);
                            }
                        }
                    }
                    std::thread::sleep(std::time::Duration::from_millis(150));
                }
            });

            Ok(())
        })
        .on_window_event(|window, event| {
            if let tauri::WindowEvent::CloseRequested { .. } = event {
                // 窗口状态记忆：保存关闭时的大小/位置/最大化
                if let Some(w) = window.get_webview_window("main") {
                    save_win_state(&w);
                }
                if let Some(core) = window.app_handle().try_state::<Core>() {
                    core.kill();
                }
                window.app_handle().exit(0);
            }
        })
        .run(tauri::generate_context!());
    let _ = app;
}
