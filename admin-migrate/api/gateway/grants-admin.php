<?php
/**
 * POST /API/gateway/grants-admin.php —— XDownload 网关授权管理（GW-GRANT-20.6.321 / R-20.6.322-006 P4）
 * （移植自参考实现；数据层改为 XDownload 现行 JSON 口径，自 admin.php / issue.php / userlog.php 同源派生）
 *
 * 鉴权：与 audit.php / userlog.php 同一套站长会话——POST JSON { user, token }，
 *   经 api/feedback/common.php 的 fb_check_token() 校验。
 *
 * 数据（均位于 FB_DATA_DIR = /www/wwwroot/xdownload-data，见 common.php；keys.php 无需新增键）：
 *   - 用户库     gateway-users.json   email → {hash, createdAt, verified, status?}（issue.php 写入）
 *   - 授权库     gateway-resources.json email → [{resource_id,label,status,grantedAt,grantedBy,revokedAt?,revokedBy?}]（admin.php 写入）
 *   - 操作日志   gateway-userlogs.json [{id,ts,email,action,detail,ip}]（issue.php / admin.php / userlog.php 写入）
 *   - 资源库     users.db resources 表（经 users-db.php udb_* 助手；SQLite/JSON 镜像自动选择）
 *   - 网关       keys.php：gateway_url + gateway_admin_key（X-Admin-Key 回环）
 *
 * 用户整型 id 为展示用合成键：按 createdAt 升序（同刻按 email）排序后 index+1，
 *   同一请求内映射一致；前端所有 user_id 参数按同一映射反解回 email。
 *
 * 动作（JSON body）：
 *   { action:"list",       user, token }                              → { ok, users, grants, resources }
 *   { action:"grant",      user, token, email, resource_id, label?, res_host?, res_port? } → { ok, message }
 *   { action:"revoke",     user, token, user_id, resource_id }        → { ok, message }
 *   { action:"grant_user", user, token, user_id }                     → { ok, message }
 *   { action:"revoke_user",user, token, user_id }                     → { ok, removed }
 *   { action:"delete_user",user, token, user_id }                     → { ok, removed_audit, mail, message }
 *   { action:"user_log",   user, token, user_id, page?, pageSize? }   → { ok, items, total, page, pageSize }
 *   { action:"user_audit", user, token, user_id, page?, pageSize? }   → { ok, items, total, page, pageSize }
 *   { action:"delete_ops", user, token, user_id, ids:[..] }           → { ok, removed, message }
 *   { action:"admin_ops",  user, token, page?, pageSize? }            → { ok, items, total, page, pageSize }
 *   { action:"admin_op_delete", user, token, ids:[..] }              → { ok, removed, message }
 *   { action:"resources_list", user, token, q? }                      → { ok, resources, gateway_ok }
 *   { action:"resource_delete", user, token, resource_id }            → { ok, gateway_ok, message }
 *   { action:"resource_kick",   user, token, resource_id }            → { ok, message }
 */

require __DIR__ . '/../feedback/common.php';
require __DIR__ . '/users-db.php';

if (($_SERVER['REQUEST_METHOD'] ?? '') !== 'POST') fb_fail('仅支持 POST', 405);
$in = json_decode((string)file_get_contents('php://input'), true);
if (!is_array($in)) fb_fail('请求体必须是 JSON');
$user = (string)($in['user'] ?? '');
$token = (string)($in['token'] ?? '');
if (!fb_check_token($user, $token)) fb_fail('未登录或登录已过期，请重新登录', 401);

/* ---------- keys.php 网关配置（与 audit.php 同读取方式；只读，不新增键） ---------- */
$keysFile = __DIR__ . '/keys.php';
if (!is_readable($keysFile)) fb_fail('网关配置缺失（api/gateway/keys.php 未放置），请联系管理员', 500);
$keys = json_decode((string)preg_replace('/^<\?php exit\(0\); \?>\s*/', '', (string)file_get_contents($keysFile)), true);
if (!is_array($keys) || empty($keys['gateway_url']) || empty($keys['gateway_admin_key'])) {
  fb_fail('网关配置不完整（gateway_url / gateway_admin_key 缺失）', 500);
}
$gwBase = rtrim((string)$keys['gateway_url'], '/');
$gwKey = (string)$keys['gateway_admin_key'];

/* ---------- 数据文件（XDownload 现行口径，路径取自 common.php FB_DATA_DIR） ---------- */
define('GWA_USERS_FILE', FB_DATA_DIR . '/gateway-users.json');
define('GWA_RES_FILE', FB_DATA_DIR . '/gateway-resources.json');
define('GWA_LOG_FILE', FB_DATA_DIR . '/gateway-userlogs.json');
define('GWA_SESS_FILE', FB_DATA_DIR . '/gateway-sessions.json');

/* ---------- 基础助手 ---------- */
function gwa_json_out(array $data): void {
  header('Content-Type: application/json; charset=utf-8');
  header('Cache-Control: no-store');
  echo json_encode($data, JSON_UNESCAPED_UNICODE);
  exit;
}
function gwa_users_load(): array {
  $j = fb_json_file_load(GWA_USERS_FILE);
  return is_array($j) ? $j : [];
}
function gwa_res_load(): array {
  $j = fb_json_file_load(GWA_RES_FILE);
  return is_array($j) ? $j : [];
}
function gwa_res_save(array $db): bool { return fb_json_file_save(GWA_RES_FILE, $db); }
function gwa_log_load(): array {
  $j = fb_json_file_load(GWA_LOG_FILE);
  return is_array($j) ? $j : [];
}
function gwa_log_save(array $rows): bool { return fb_json_file_save(GWA_LOG_FILE, $rows); }
function gwa_ms_fmt($ms): string {
  $ms = (int)$ms;
  return $ms > 0 ? date('Y-m-d H:i', (int)($ms / 1000) + 8 * 3600) : '';
}
function gwa_valid_rid(string $r): bool { return (bool)preg_match('/^[A-Za-z0-9._-]{1,128}$/', $r); }

/** 用户整型 id 映射：按 createdAt 升序（同刻按 email）排序，id = index+1。 */
function gwa_id_map(array $users): array {
  $emails = array_keys($users);
  usort($emails, function ($a, $b) use ($users) {
    $ca = (int)($users[$a]['createdAt'] ?? 0);
    $cb = (int)($users[$b]['createdAt'] ?? 0);
    if ($ca !== $cb) return $ca <=> $cb;
    return strcmp($a, $b);
  });
  $byId = [];
  foreach ($emails as $i => $e) $byId[(string)($i + 1)] = $e;
  return $byId;
}
function gwa_user_by_id(array $users, int $uid): ?string {
  $map = gwa_id_map($users);
  return $map[(string)$uid] ?? null;
}

/** 管理员操作留痕（与 userlog.php ul_admin_op / admin.php ga_admin_op 同构；admin_* 前缀进管理员操作日志） */
function gwa_admin_op(string $operator, string $op, string $detail): void {
  $rows = gwa_log_load();
  $maxId = 0;
  foreach ($rows as $e) { if (is_array($e) && (int)($e['id'] ?? 0) > $maxId) $maxId = (int)$e['id']; }
  $rows[] = ['id' => $maxId + 1, 'ts' => fb_now_ms(), 'email' => $operator,
    'action' => $op, 'detail' => $detail, 'ip' => fb_client_ip()];
  gwa_log_save($rows);
}

/** 回环调用网关管理端点（X-Admin-Key；与 admin.php ga_gw_call 同构，软失败返回 null 供调用方判断） */
function gwa_admin_call(string $method, string $path, array $body = []): ?array {
  global $gwBase, $gwKey;
  $ctx = stream_context_create(['http' => [
    'method' => $method, 'timeout' => 5, 'ignore_errors' => true,
    'header' => "Content-Type: application/json; charset=utf-8\r\nX-Admin-Key: " . $gwKey
      . "\r\nUser-Agent: xdownload-grants-admin\r\n"
      . ((string)($_SERVER['REMOTE_ADDR'] ?? '') !== '' ? 'X-Real-IP: ' . (string)$_SERVER['REMOTE_ADDR'] . "\r\nX-Admin-Client-IP: " . (string)$_SERVER['REMOTE_ADDR'] . "\r\n" : ''),
    'content' => $body ? (string)json_encode($body, JSON_UNESCAPED_UNICODE) : '',
  ]]);
  $resp = @file_get_contents($gwBase . $path, false, $ctx);
  if ($resp === false) return null;
  $j = json_decode((string)$resp, true);
  return is_array($j) ? $j : null;
}

/* ---------- 网关运行时资源注册（grant 可选 res_host/res_port，与 admin.php 同语义） ---------- */
function gwa_gateway_register(string $rid, string $label, string $host, int $port): void {
  global $gwBase, $gwKey;
  $body = json_encode(['id' => $rid, 'name' => $label, 'host' => $host, 'port' => $port,
    'allowed_roles' => ['user', 'admin']], JSON_UNESCAPED_UNICODE);
  $ctx = stream_context_create(['http' => ['method' => 'POST', 'timeout' => 8, 'ignore_errors' => true,
    'header' => "Content-Type: application/json; charset=utf-8\r\nX-Admin-Key: " . $gwKey
      . "\r\nX-Admin-Client-IP: " . fb_client_ip(),
    'content' => $body]]);
  $resp = @file_get_contents($gwBase . '/admin/register-resource', false, $ctx);
  $code = 0;
  foreach (($http_response_header ?? []) as $h) { if (preg_match('#^HTTP/\S+\s+(\d{3})#', $h, $m)) { $code = (int)$m[1]; break; } }
  $j = json_decode((string)$resp, true);
  if ($code >= 400 || !is_array($j) || empty($j['ok'])) {
    fb_fail('网关资源注册失败（HTTP ' . $code . '）：' . (string)($j['message'] ?? '响应异常'), 502);
  }
}

/* ---------- 默认资源表（grant_user 用）：keys.php resources 可选 → users.db resources 表回退 ---------- */
function gwa_default_resources(): array {
  global $keys;
  $out = [];
  foreach ((array)($keys['resources'] ?? []) as $r) {
    if (is_array($r) && (string)($r['id'] ?? '') !== '') {
      $out[] = ['id' => (string)$r['id'], 'label' => (string)($r['label'] ?? $r['id'])];
    }
  }
  if (!$out) {
    foreach (udb_resources_all() as $r) {
      if (!is_array($r)) continue;
      $rid = (string)($r['id'] ?? '');
      if ($rid !== '' && ($r['status'] ?? '') !== 'revoked') {
        $out[] = ['id' => $rid, 'label' => (string)($r['label'] ?? $rid)];
      }
    }
  }
  return $out;
}

$action = (string)($in['action'] ?? '');
$users = gwa_users_load();

switch ($action) {

  /* ---------- list：users + grants + resources（admin.html gwgrRender 契约字段） ---------- */
  case 'list': {
    $byId = gwa_id_map($users);
    $userRows = [];
    foreach ($byId as $id => $email) {
      $u = $users[$email];
      if (!is_array($u)) continue;
      $userRows[] = [
        'id' => (int)$id,
        'email' => $email,
        'created_at' => gwa_ms_fmt($u['createdAt'] ?? 0),
        'status' => (string)($u['status'] ?? 'active'),
        'verified' => (int)($u['verified'] ?? 0) ? 1 : 0,
      ];
    }
    $db = gwa_res_load();
    $grantRows = [];
    foreach ($db as $email => $list) {
      if (!is_array($list)) continue;
      $uid = null;
      foreach ($byId as $id => $e) { if ($e === $email) { $uid = (int)$id; break; } }
      foreach ($list as $g) {
        if (!is_array($g)) continue;
        $grantRows[] = [
          'user_id' => $uid,
          'resource_id' => (string)($g['resource_id'] ?? ''),
          'label' => (string)($g['label'] ?? ''),
          'granted_at' => gwa_ms_fmt($g['grantedAt'] ?? 0),
          'email' => $email,
        ];
      }
    }
    $resources = [];
    foreach (gwa_default_resources() as $r) $resources[] = ['id' => $r['id'], 'label' => $r['label']];
    gwa_json_out(['ok' => true, 'users' => $userRows, 'grants' => $grantRows, 'resources' => $resources]);
  }

  /* ---------- grant：给邮箱开通资源（写 gateway-resources.json；可选网关运行时注册） ---------- */
  case 'grant': {
    $email = strtolower(trim((string)($in['email'] ?? '')));
    $rid = trim((string)($in['resource_id'] ?? ''));
    $label = trim((string)($in['label'] ?? ''));
    if (!filter_var($email, FILTER_VALIDATE_EMAIL)) fb_fail('邮箱格式不正确');
    if (!gwa_valid_rid($rid)) fb_fail('resource_id 只允许字母/数字/._- 且 ≤128 字符');
    if (mb_strlen($label) > 128) fb_fail('label 过长（≤128 字符）');
    if (!isset($users[$email]) || !is_array($users[$email])) fb_fail('该邮箱尚未在网关服务台注册', 404);
    if (($users[$email]['status'] ?? 'active') === 'self_deleted') fb_fail('该用户已自行注销账号，无法授权', 409);
    $host = strtolower(trim((string)($in['res_host'] ?? '')));
    $port = (int)($in['res_port'] ?? 0);
    if ($host !== '' && $port >= 1 && $port <= 65535) gwa_gateway_register($rid, $label !== '' ? $label : $rid, $host, $port);
    $db = gwa_res_load();
    foreach ((array)($db[$email] ?? []) as $g) {
      if (is_array($g) && (string)($g['resource_id'] ?? '') === $rid && ($g['status'] ?? '') === 'approved') {
        gwa_json_out(['ok' => true, 'message' => '该资源已在授权列表中：' . $email . ' → ' . $rid]);
      }
    }
    $db[$email][] = ['resource_id' => $rid, 'label' => $label !== '' ? $label : $rid,
      'status' => 'approved', 'grantedAt' => fb_now_ms(), 'grantedBy' => $user];
    if (!gwa_res_save($db)) fb_fail('服务器存储写入失败', 500);
    gwa_admin_op($user, 'admin_grant', '管理员开通授权：' . $email . ' → ' . $rid);
    gwa_json_out(['ok' => true, 'message' => '已授权：' . $email . ' → ' . $rid]);
  }

  /* ---------- revoke：吊销单条授权（置 revoked，保留留痕） ---------- */
  case 'revoke': {
    $uid = (int)($in['user_id'] ?? 0);
    $rid = trim((string)($in['resource_id'] ?? ''));
    if ($uid <= 0 || !gwa_valid_rid($rid)) fb_fail('参数不合法');
    $email = gwa_user_by_id($users, $uid);
    if ($email === null) fb_fail('用户不存在', 404);
    $db = gwa_res_load();
    $removed = 0;
    foreach (($db[$email] ?? []) as $i => $g) {
      if (is_array($g) && (string)($g['resource_id'] ?? '') === $rid && ($g['status'] ?? '') === 'approved') {
        $db[$email][$i]['status'] = 'revoked';
        $db[$email][$i]['revokedAt'] = fb_now_ms();
        $db[$email][$i]['revokedBy'] = 'admin:' . $user;
        $removed++;
      }
    }
    if ($removed) gwa_res_save($db);
    gwa_admin_op($user, 'admin_revoke', '管理员吊销授权：user_id=' . $uid . '（' . $email . '），' . $rid);
    gwa_json_out(['ok' => true, 'message' => '已吊销授权：' . $email . ' → ' . $rid]);
  }

  /* ---------- grant_user：整户开通（默认资源 = keys.resources / users.db 第一项） ---------- */
  case 'grant_user': {
    $uid = (int)($in['user_id'] ?? 0);
    $email = gwa_user_by_id($users, $uid);
    if ($email === null) fb_fail('用户不存在', 404);
    if (($users[$email]['status'] ?? 'active') === 'self_deleted') fb_fail('该用户已自行注销账号，无法授权', 409);
    $res0 = gwa_default_resources()[0] ?? null;
    if ($res0 === null) fb_fail('默认资源未配置（keys.php resources 或 users.db resources 表均为空）', 500);
    $rid = (string)$res0['id'];
    $label = (string)$res0['label'];
    $db = gwa_res_load();
    foreach ((array)($db[$email] ?? []) as $g) {
      if (is_array($g) && (string)($g['resource_id'] ?? '') === $rid && ($g['status'] ?? '') === 'approved') {
        gwa_json_out(['ok' => true, 'message' => '该用户已持有默认资源授权：' . $email . ' → ' . $rid]);
      }
    }
    $db[$email][] = ['resource_id' => $rid, 'label' => $label, 'status' => 'approved',
      'grantedAt' => fb_now_ms(), 'grantedBy' => $user];
    if (!gwa_res_save($db)) fb_fail('服务器存储写入失败', 500);
    gwa_admin_op($user, 'admin_grant_user', '管理员整户开通授权：' . $email . ' → ' . $rid);
    gwa_json_out(['ok' => true, 'message' => '已授权：' . $email . ' → ' . $rid]);
  }

  /* ---------- revoke_user：整户取消授权（保留账号与日志） ---------- */
  case 'revoke_user': {
    $uid = (int)($in['user_id'] ?? 0);
    $email = gwa_user_by_id($users, $uid);
    if ($email === null) fb_fail('用户不存在', 404);
    $db = gwa_res_load();
    $removed = 0;
    foreach (($db[$email] ?? []) as $i => $g) {
      if (is_array($g) && ($g['status'] ?? '') === 'approved') {
        $db[$email][$i]['status'] = 'revoked';
        $db[$email][$i]['revokedAt'] = fb_now_ms();
        $db[$email][$i]['revokedBy'] = 'admin:' . $user;
        $removed++;
      }
    }
    if ($removed) gwa_res_save($db);
    gwa_admin_op($user, 'admin_revoke_user', '管理员整户取消授权：' . $email . '（' . $removed . ' 项）');
    gwa_json_out(['ok' => true, 'removed' => $removed,
      'message' => '已取消 ' . $email . ' 的全部授权（' . $removed . ' 项）']);
  }

  /* ---------- delete_user：彻底删除用户（授权+日志+账号+会话；网关审计清空；邮件通知） ---------- */
  case 'delete_user': {
    $uid = (int)($in['user_id'] ?? 0);
    $email = gwa_user_by_id($users, $uid);
    if ($email === null) fb_fail('用户不存在', 404);
    $createdAt = gwa_ms_fmt($users[$email]['createdAt'] ?? 0);
    // 1) 网关侧：清空该用户关联审计（/admin/audit-clear，与 admin.php delete_user 同端点）
    $purge = gwa_admin_call('POST', '/admin/audit-clear', ['user' => $email]);
    $removedAudit = is_array($purge) ? (int)($purge['removed'] ?? 0) : -1;
    // 2) 授权库清除该户全部授权行
    $db = gwa_res_load();
    if (isset($db[$email])) { unset($db[$email]); gwa_res_save($db); }
    // 3) 删除操作日志（admin_* 留痕行 email=管理员，天然不受影响）
    $logs = gwa_log_load();
    $logs = array_values(array_filter($logs, function ($e) use ($email) {
      return !(is_array($e) && strtolower((string)($e['email'] ?? '')) === $email);
    }));
    gwa_log_save($logs);
    // 4) 删除用户与其网关会话
    unset($users[$email]);
    fb_json_file_save(GWA_USERS_FILE, $users);
    $sess = fb_json_file_load(GWA_SESS_FILE);
    if (is_array($sess)) {
      foreach ($sess as $tk => $s) {
        if (is_array($s) && strtolower((string)($s['user'] ?? '')) === $email) unset($sess[$tk]);
      }
      fb_json_file_save(GWA_SESS_FILE, $sess);
    }
    // 5) 管理员删除留痕（不关联被删用户，避免被级联清掉）
    gwa_admin_op($user, 'admin_delete_user',
      '管理员删除用户：' . $email . '（授权/日志/账号/会话已清除，注册于 ' . $createdAt
      . '，网关审计清除 ' . ($removedAudit < 0 ? '失败/不可达' : $removedAudit . ' 条') . '）');
    // 6) 邮件通知被删用户
    $mailSent = fb_mail_send($email,
      '[XDownload] 云网关账号已被删除',
      "您好：\n\n您在 XDownload 云网关用户服务台（https://xdownload.cn/gw-admin.html）的账号（" . $email . "）"
      . "已被管理员删除，关联授权与操作记录已一并清除。\n"
      . "如有疑问请通过 XDownload 官网反馈渠道联系我们。\n\n"
      . "—— XDownload 云网关\n" . gmdate('Y-m-d\TH:i:s\Z'));
    gwa_json_out(['ok' => true, 'removed_audit' => $removedAudit, 'mail' => $mailSent === true,
      'message' => '已删除 ' . $email . '（网关审计清除 ' . ($removedAudit < 0 ? '失败/不可达' : $removedAudit . ' 条')
        . '，邮件' . ($mailSent === true ? '已发送' : '发送失败：' . $mailSent) . '）']);
  }

  /* ---------- user_log：该用户操作日志分页（gateway-userlogs.json，最新在前） ---------- */
  case 'user_log': {
    $uid = (int)($in['user_id'] ?? 0);
    $email = gwa_user_by_id($users, $uid);
    if ($email === null) fb_fail('用户不存在', 404);
    $page = max(1, (int)($in['page'] ?? 1));
    $pageSize = (int)($in['pageSize'] ?? 10);
    if ($pageSize < 1 || $pageSize > 100) $pageSize = 10;
    $rows = [];
    foreach (gwa_log_load() as $e) {
      if (!is_array($e) || strtolower((string)($e['email'] ?? '')) !== $email) continue;
      $rows[] = ['id' => (int)($e['id'] ?? 0), 'ts' => gwa_ms_fmt($e['ts'] ?? 0),
        'op' => (string)($e['action'] ?? ''), 'detail' => (string)($e['detail'] ?? ''),
        'ip' => (string)($e['ip'] ?? '')];
    }
    usort($rows, function ($a, $b) { return $b['id'] <=> $a['id']; });
    $total = count($rows);
    gwa_json_out(['ok' => true, 'items' => array_slice($rows, ($page - 1) * $pageSize, $pageSize),
      'total' => $total, 'page' => $page, 'pageSize' => $pageSize]);
  }

  /* ---------- user_audit：该用户网关审计分页（代理 /admin/audit?user=email&limit=500） ---------- */
  case 'user_audit': {
    $uid = (int)($in['user_id'] ?? 0);
    $email = gwa_user_by_id($users, $uid);
    if ($email === null) fb_fail('用户不存在', 404);
    $page = max(1, (int)($in['page'] ?? 1));
    $pageSize = (int)($in['pageSize'] ?? 10);
    if ($pageSize < 1 || $pageSize > 100) $pageSize = 10;
    $j = gwa_admin_call('GET', '/admin/audit?user=' . urlencode($email) . '&limit=500');
    if (!is_array($j) || ($j['ok'] ?? false) !== true || !isset($j['events']) || !is_array($j['events'])) {
      fb_fail('网关不可达或审计读取失败，请稍后重试', 502);
    }
    $events = array_values($j['events']); // 网关已按最新在前排序
    $total = count($events);
    gwa_json_out(['ok' => true, 'items' => array_slice($events, ($page - 1) * $pageSize, $pageSize),
      'total' => $total, 'page' => $page, 'pageSize' => $pageSize]);
  }

  /* ---------- delete_ops：删除该用户操作日志（id 白名单 + email 归属校验） ---------- */
  case 'delete_ops': {
    $uid = (int)($in['user_id'] ?? 0);
    $email = gwa_user_by_id($users, $uid);
    if ($email === null) fb_fail('用户不存在', 404);
    $ids = $in['ids'] ?? [];
    if (!is_array($ids) || !count($ids) || count($ids) > 500) fb_fail('ids 为空或超限（1-500）');
    $clean = [];
    foreach ($ids as $id) {
      if (!is_numeric($id) || (int)$id <= 0) fb_fail('存在不合法的日志 id');
      $clean[] = (int)$id;
    }
    $logs = gwa_log_load();
    $kept = [];
    $removed = 0;
    foreach ($logs as $e) {
      $hit = is_array($e) && in_array((int)($e['id'] ?? 0), $clean, true)
        && strtolower((string)($e['email'] ?? '')) === $email
        && substr((string)($e['action'] ?? ''), 0, 6) !== 'admin_';
      if ($hit) { $removed++; continue; }
      $kept[] = $e;
    }
    if ($removed) gwa_log_save($kept);
    gwa_admin_op($user, 'admin_delete_ops', '管理员删除操作日志：' . $email . '（' . $removed . ' 条）');
    gwa_json_out(['ok' => true, 'removed' => $removed, 'message' => '已删除 ' . $removed . ' 条操作日志']);
  }

  /* ---------- admin_ops：管理员操作留痕分页（userlogs 中全部 admin_* 前缀，最新在前） ---------- */
  case 'admin_ops': {
    $page = max(1, (int)($in['page'] ?? 1));
    $pageSize = (int)($in['pageSize'] ?? 20);
    if ($pageSize < 1 || $pageSize > 100) $pageSize = 20;
    $rows = [];
    foreach (gwa_log_load() as $e) {
      if (!is_array($e) || substr((string)($e['action'] ?? ''), 0, 6) !== 'admin_') continue;
      $rows[] = ['id' => (int)($e['id'] ?? 0), 'email' => (string)($e['email'] ?? ''),
        'op' => (string)($e['action'] ?? ''), 'detail' => (string)($e['detail'] ?? ''),
        'ip' => (string)($e['ip'] ?? ''), 'ts' => gwa_ms_fmt($e['ts'] ?? 0)];
    }
    usort($rows, function ($a, $b) { return $b['id'] <=> $a['id']; });
    $total = count($rows);
    gwa_json_out(['ok' => true, 'items' => array_slice($rows, ($page - 1) * $pageSize, $pageSize),
      'total' => $total, 'page' => $page, 'pageSize' => $pageSize]);
  }

  /* ---------- admin_op_delete：批量删除管理员留痕（仅 admin_* 前缀行） ---------- */
  case 'admin_op_delete': {
    $ids = $in['ids'] ?? [];
    if (!is_array($ids) || !count($ids) || count($ids) > 500) fb_fail('ids 为空或超限（1-500）');
    $clean = [];
    foreach ($ids as $id) {
      if (!is_numeric($id) || (int)$id <= 0) fb_fail('存在不合法的日志 id');
      $clean[] = (int)$id;
    }
    $logs = gwa_log_load();
    $kept = [];
    $removed = 0;
    foreach ($logs as $e) {
      $hit = is_array($e) && in_array((int)($e['id'] ?? 0), $clean, true)
        && substr((string)($e['action'] ?? ''), 0, 6) === 'admin_';
      if ($hit) { $removed++; continue; }
      $kept[] = $e;
    }
    if ($removed) gwa_log_save($kept);
    gwa_admin_op($user, 'admin_ops_delete', '管理员删除管理员操作日志：成功 ' . $removed . ' / 请求 ' . count($clean) . ' 条');
    gwa_json_out(['ok' => true, 'removed' => $removed, 'message' => '已删除 ' . $removed . ' 条管理员操作日志']);
  }

  /* ===================== 用户资源管理（R-20.6.322-006 P4） ===================== */

  case 'resources_list': {
    $q = trim((string)($in['q'] ?? ''));
    $j = gwa_admin_call('POST', '/admin/resource', ['action' => 'status']);
    $gwOk = is_array($j) && ($j['ok'] ?? false) === true;
    $rows = [];
    $seen = [];
    if ($gwOk) {
      foreach ((array)($j['resources'] ?? []) as $r) {
        if (!is_array($r)) continue;
        $rid = (string)($r['id'] ?? '');
        if ($rid === '') continue;
        $seen[$rid] = true;
        $rows[] = [
          'id' => $rid,
          'owner_email' => (string)($r['owner'] ?? $r['owner_email'] ?? ''),
          'label' => (string)($r['label'] ?? $r['name'] ?? ''),
          'mode' => (string)($r['mode'] ?? ''),
          'backend' => (string)($r['backend'] ?? ''),
          'status' => (string)($r['status'] ?? ''),
          'created_at' => (int)($r['created_at'] ?? 0) > 0 ? gwa_ms_fmt($r['created_at']) : (string)($r['created_at'] ?? ''),
          'gw_status' => (string)($r['status'] ?? ''),
          'agent_online' => (bool)($r['agent_online'] ?? false),
        ];
      }
    }
    foreach (udb_resources_all() as $r) {
      if (!is_array($r)) continue;
      $rid = (string)($r['id'] ?? '');
      if ($rid === '' || isset($seen[$rid])) continue;
      $rows[] = [
        'id' => $rid,
        'owner_email' => (string)($r['owner_email'] ?? ''),
        'label' => (string)($r['label'] ?? ''),
        'mode' => (string)($r['mode'] ?? 'direct'),
        'backend' => (string)($r['backend'] ?? ''),
        'status' => (string)($r['status'] ?? 'pending'),
        'created_at' => gwa_ms_fmt($r['created_at'] ?? 0),
        'gw_status' => null,
        'agent_online' => null,
      ];
    }
    if ($q !== '') {
      $rows = array_values(array_filter($rows, function ($r) use ($q) {
        return stripos((string)($r['owner_email'] ?? ''), $q) !== false
          || stripos((string)($r['id'] ?? ''), $q) !== false;
      }));
    }
    gwa_json_out(['ok' => true, 'resources' => $rows, 'gateway_ok' => $gwOk]);
  }

  case 'resource_delete': {
    $rid = trim((string)($in['resource_id'] ?? ''));
    if (!gwa_valid_rid($rid)) fb_fail('resource_id 不合法');
    $owner = '';
    $row = udb_resource_get($rid);
    if (is_array($row)) $owner = (string)($row['owner_email'] ?? '');
    if ($owner === '') {
      foreach (gwa_res_load() as $email => $list) {
        foreach ((array)$list as $g) {
          if (is_array($g) && (string)($g['resource_id'] ?? '') === $rid) { $owner = $email; break 2; }
        }
      }
    }
    $j = gwa_admin_call('POST', '/admin/resource', array_filter(
      ['action' => 'delete', 'id' => $rid, 'owner' => $owner !== '' ? $owner : null],
      function ($v) { return $v !== null; }));
    $gwOk = is_array($j) && ($j['ok'] ?? false) === true;
    if ($row) udb_resource_revoke($rid);
    // 静态授权库同 rid 授权一并吊销
    $db = gwa_res_load();
    foreach ($db as $email => $list) {
      if (!is_array($list)) continue;
      foreach ($list as $i => $g) {
        if (is_array($g) && (string)($g['resource_id'] ?? '') === $rid && ($g['status'] ?? '') === 'approved') {
          $db[$email][$i]['status'] = 'revoked';
          $db[$email][$i]['revokedAt'] = fb_now_ms();
          $db[$email][$i]['revokedBy'] = 'admin:' . $user;
        }
      }
    }
    gwa_res_save($db);
    gwa_admin_op($user, 'admin_resource_delete',
      '管理员删除用户资源：' . $rid . '（owner=' . $owner . '，网关摘除' . ($gwOk ? '成功' : '失败/不可达') . '）');
    gwa_json_out(['ok' => true, 'gateway_ok' => $gwOk,
      'message' => '已删除资源 ' . $rid . '（授权已清除；网关' . ($gwOk ? '已同步摘除' : '不可达，重启后以本地 revoked 态为准') . '）']);
  }

  case 'resource_kick': {
    $rid = trim((string)($in['resource_id'] ?? ''));
    if (!gwa_valid_rid($rid)) fb_fail('resource_id 不合法');
    $j = gwa_admin_call('POST', '/admin/resource', ['action' => 'detach', 'id' => $rid]);
    if (!is_array($j) || ($j['ok'] ?? false) !== true) fb_fail('网关不可达或摘除失败，请稍后重试', 502);
    gwa_admin_op($user, 'admin_agent_kick', '管理员强制摘除 Agent：' . $rid);
    gwa_json_out(['ok' => true,
      'message' => (string)($j['message'] ?? ((bool)($j['detached'] ?? false) ? '已强制摘除 Agent 在线通道' : '该资源当前无在线 Agent'))]);
  }

  default:
    fb_fail('未知 action');
}
