// GENERATED — 勿手改，源：engine-api.schema.json
// 源 SHA-256: engine-api.schema.json 5415f0070b43b214ce325ba52bd9491942acad6d8c3a06e64cd9cb60e3721144
// 源 SHA-256: errors.json 1acfef51b45ca4b688d0b46916c7932f5094cd2bd4e0772c1d921562595a0a68
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 1
// 可空性约定: required 字段无 ?；required + nullable 使用 T | null；optional 字段使用 ?。
// 缺席 vs null: 可选字段缺席表示默认语义；显式 null 仅在该字段类型含 null 时合法。
import { ErrorCode, EngineState, TaskKind, TaskState, ConflictPolicy, TaskField, SettingKey, ChecksumAlgo, TaskFilter, TaskSortKey, TaskInclude, TaskAction, LogLevel, TaskNotifyKind, RequestMethod, EventType } from './XdEnums';

// ---------- 类型别名 ----------
/** ContractVersion。 */
export type ContractVersion = 1;

/** EpochSec。 */
export type EpochSec = number;

/** ByteCount。 */
export type ByteCount = number;

/** BytesPerSec。 */
export type BytesPerSec = number;

/** WarningCode。 */
export type WarningCode = string;

/** QueueStatsResult。 */
export type QueueStatsResult = QueueStats;

// ---------- 数据模型 ----------
/** Error。 */
export interface ErrorObject {
  code: ErrorCode;
  retryable: boolean;
  detail?: string;
}

/** TaskSummary。 */
export interface TaskSummary {
  id: string;
  rev: number;
  kind: TaskKind;
  state: TaskState;
  name: string;
  totalBytes: number | null;
  completedBytes: ByteCount;
  speedBps: BytesPerSec;
  etaSec: number | null;
  connections: number;
  targetRef: string;
  relPath: string;
  error: ErrorObject | null;
  createdAt: EpochSec;
  startedAt: EpochSec | null;
  completedAt: EpochSec | null;
}

/** QueueStats。 */
export interface QueueStats {
  active: number;
  waiting: number;
  paused: number;
  speedBps: BytesPerSec;
  sessionDown?: ByteCount;
  sessionUp?: ByteCount;
  upBps?: BytesPerSec;
}

/** SettingsValues。 */
export interface SettingsValues {
  defaultTargetRef: string;
  defaultRelDir: string;
  conflict: ConflictPolicy;
  maxConcurrent: number;
  connectionsPerTask: number;
  globalLimitBps: BytesPerSec;
}

/** SettingsPatch。 */
export interface SettingsPatch {
  defaultTargetRef?: string;
  defaultRelDir?: string;
  conflict?: ConflictPolicy;
  maxConcurrent?: number;
  connectionsPerTask?: number;
  globalLimitBps?: BytesPerSec;
}

/** ChecksumSpec。 */
export interface ChecksumSpec {
  algo: ChecksumAlgo;
  expected: string;
}

/** TaskAddOptions。 */
export interface TaskAddOptions {
  targetRef?: string;
  relDir?: string;
  fileName?: string;
  headersRef?: string;
  proxyRef?: string;
  checksum?: ChecksumSpec;
  conflict?: ConflictPolicy;
  startPaused?: boolean;
  connections?: number;
}

/** TaskAddParams。 */
export interface TaskAddParams {
  urls: Array<TaskAddUrl>;
  options?: TaskAddOptions;
}

/** TaskAddParams.urls[]。 */
export interface TaskAddUrl {
  url: string;
  kind?: TaskKind;
}

/** TaskAddResult。 */
export interface TaskAddResult {
  tasks: Array<TaskAddTaskResult>;
}

/** TaskAddResult.tasks[]。 */
export interface TaskAddTaskResult {
  id: string;
  state: TaskState;
  name?: string;
}

/** TaskListParams。 */
export interface TaskListParams {
  filter?: TaskFilter;
  sort?: TaskSort;
  cursor?: string | null;
  limit?: number;
}

/** TaskListParams.sort。 */
export interface TaskSort {
  key?: TaskSortKey;
  desc?: boolean;
}

/** TaskListResult。 */
export interface TaskListResult {
  items: Array<TaskSummary>;
  total: number;
  rev: number;
  nextCursor?: string;
}

/** TaskGetParams。 */
export interface TaskGetParams {
  id: string;
  include?: Array<TaskInclude> | null;
}

/** TaskActionParams。 */
export interface TaskActionParams {
  ids: Array<string>;
  action: TaskAction;
  deleteFiles?: boolean;
}

/** TaskActionItemResult。 */
export interface TaskActionItemResult {
  id: string;
  ok: boolean;
  error?: ErrorObject | null;
}

/** TaskActionResult。 */
export interface TaskActionResult {
  results: Array<TaskActionItemResult>;
}

/** SettingsGetParams。 */
export interface SettingsGetParams {
  group?: string | null;
}

/** SettingsGetResult。 */
export interface SettingsGetResult {
  rev: number;
  values: SettingsValues;
}

/** SettingsPatchParams。 */
export interface SettingsPatchParams {
  rev: number;
  patch: SettingsPatch;
}

/** SettingsPatchResult。 */
export interface SettingsPatchResult {
  rev: number;
  values: SettingsValues;
}

/** QueueStatsParams。 */
export interface QueueStatsParams {
}

/** EventsResyncParams。 */
export interface EventsResyncParams {
  sinceSeq?: number | null;
  cursor?: string | null;
}

/** EventsResyncResult。 */
export interface EventsResyncResult {
  sessionSeq: number;
  seq: number;
  tasks: Array<TaskSummary>;
  stats: QueueStats;
  settingsRev: number;
  reset: boolean;
}

/** EngineStartParams。 */
export interface EngineStartParams {
  dataDir?: string;
  workDir?: string;
  logLevel?: LogLevel;
  flags?: Record<string, unknown>;
}

/** EngineStartResult。 */
export interface EngineStartResult {
  state: "running";
}

/** EngineInfoParams。 */
export interface EngineInfoParams {
}

/** EngineInfoResult。 */
export interface EngineInfoResult {
  version: string;
  abi: number;
  caps: Array<string>;
  sessionSeq: number;
  contractVersion?: number;
  minClientVersion?: number;
}

/** EngineStopParams。 */
export interface EngineStopParams {
  flush?: boolean;
}

/** EngineStopResult。 */
export interface EngineStopResult {
  state: "stopped";
}

/** EngineStateEventData。 */
export interface EngineStateEventData {
  state: EngineState;
}

/** TaskUpsertEventData。 */
export interface TaskUpsertEventData {
  task: TaskSummary;
  changed: Array<TaskField>;
}

/** TaskRemovedEventData。 */
export interface TaskRemovedEventData {
  id: string;
}

/** TaskNotifyEventData。 */
export interface TaskNotifyEventData {
  id: string;
  kind: TaskNotifyKind;
  code?: ErrorCode | null;
}

/** SettingsChangedEventData。 */
export interface SettingsChangedEventData {
  rev: number;
  changed: Array<SettingKey>;
}

/** EngineWarningEventData。 */
export interface EngineWarningEventData {
  code: WarningCode;
  detail?: string;
}

/** Request。 */
export interface Request {
  v: ContractVersion;
  method: RequestMethod;
  params: Record<string, unknown>;
  id?: string;
  timeoutMs?: number;
}

/** Response。 */
export interface Response {
  v: ContractVersion;
  ok: boolean;
  result?: Record<string, unknown>;
  error?: ErrorObject;
}

/** Event。 */
export interface Event {
  v: ContractVersion;
  seq: number;
  ts: EpochSec;
  type: EventType;
  data: Record<string, unknown>;
  coalesced?: boolean;
}
