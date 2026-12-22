// GENERATED — 勿手改，源：engine-api.v2.schema.json
// 源 SHA-256: engine-api.v2.schema.json bb314b4452a1f5c6a6e4f71bf6ca2a5a461241ffe799fdd81a5066735d774eb0
// 源 SHA-256: errors.v2.json 5b87708da9a27c377e79bfa5ef59be52f7b239494b2e5ca6609805a2afecc132
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 2
// 可空性约定: required 字段无 ?；required + nullable 使用 T | null；optional 字段使用 ?。
// 缺席 vs null: 可选字段缺席表示默认语义；显式 null 仅在该字段类型含 null 时合法。
import { ErrorCode, EngineState, TaskKind, TaskState, ConflictPolicy, TaskField, SettingKey, TaskFilter, TaskSortKey, TaskAction, LogLevel, TaskNotifyKind, RequestMethod, EventType, ChecksumAlgo, ChecksumStatusKind, MetadataState, ConnectionState, SegmentState, TrackerState, ProbeKind, SettingsGroup, TaskInclude } from './XdEnums';

// ---------- 类型别名 ----------
/** ContractVersion。 */
export type ContractVersion = 2;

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

/** TaskSelectFilesResult。 */
export type TaskSelectFilesResult = TaskMutationResult;

/** TaskUpdateResult。 */
export type TaskUpdateResult = TaskMutationResult;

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
  limitBps?: BytesPerSec;
  effectiveLimitBps?: BytesPerSec;
  checksum?: ChecksumStatus;
  metadataState?: MetadataState;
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
  limitBps?: BytesPerSec;
  selectedFiles?: Array<number>;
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
  kind?: TaskKind;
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
  group?: SettingsGroup | null;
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
  abi: 1;
  caps: Array<string>;
  sessionSeq: number;
  contractVersion: 2;
  minClientVersion: 2;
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

/** ChecksumStatus。 */
export interface ChecksumStatus {
  algo: ChecksumAlgo;
  expected: string;
  actual: string | null;
  status: ChecksumStatusKind;
  reason?: string;
}

/** TaskDetail。 */
export interface TaskDetail {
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
  limitBps?: BytesPerSec;
  effectiveLimitBps?: BytesPerSec;
  checksum?: ChecksumStatus;
  metadataState?: MetadataState;
  files?: Array<FileEntry>;
  peers?: Array<PeerEntry>;
  connectionList?: Array<ConnectionEntry>;
  segments?: Array<SegmentEntry>;
  trackers?: Array<TrackerEntry>;
  avgSpeedBps?: BytesPerSec;
  elapsedSec?: number;
  sourceUrls?: Array<string>;
  truncated?: Array<TaskInclude>;
  publishRetryable?: boolean;
}

/** FileEntry。 */
export interface FileEntry {
  index: number;
  path: string;
  lengthBytes: ByteCount;
  completedBytes: ByteCount;
  selected: boolean;
}

/** PeerEntry。 */
export interface PeerEntry {
  address: string;
  client?: string;
  downBps: BytesPerSec;
  upBps: BytesPerSec;
  progressPermille?: number;
  flags?: Array<string>;
}

/** ConnectionEntry。 */
export interface ConnectionEntry {
  id: string;
  url?: string;
  remote?: string;
  state: ConnectionState;
  downBps: BytesPerSec;
  upBps: BytesPerSec;
  source?: string;
}

/** SegmentEntry。 */
export interface SegmentEntry {
  index: number;
  startByte: ByteCount;
  endByte: ByteCount;
  completedBytes: ByteCount;
  state: SegmentState;
}

/** TrackerEntry。 */
export interface TrackerEntry {
  url: string;
  state: TrackerState;
  peers?: number;
  seeds?: number;
  lastError?: string;
}

/** TaskMutationResult。 */
export interface TaskMutationResult {
  task: TaskSummary;
}

/** TaskSelectFilesParams。 */
export interface TaskSelectFilesParams {
  id: string;
  selected: Array<number>;
}

/** TaskUpdatePatch。 */
export interface TaskUpdatePatch {
  limitBps?: BytesPerSec;
  connections?: number;
  checksum?: ChecksumSpec;
  headersRef?: string;
  proxyRef?: string;
  sourceUrls?: Array<string>;
  fileName?: string;
}

/** TaskUpdateParams。 */
export interface TaskUpdateParams {
  id: string;
  rev?: number;
  patch: TaskUpdatePatch;
}

/** TaskReorderParams。 */
export interface TaskReorderParams {
  id: string;
  toIndex: number;
}

/** TaskReorderResult。 */
export interface TaskReorderResult {
  ok: boolean;
}

/** UrlProbeParams。 */
export interface UrlProbeParams {
  url: string;
  headersRef?: string;
  proxyRef?: string;
}

/** ProbeResult。 */
export interface ProbeResult {
  kind: ProbeKind;
  contentType: string | null;
  statusCode: number | null;
  finalUrl: string | null;
  totalBytes: ByteCount | null;
  fileNameHint: string | null;
  probedAt: EpochSec;
}
