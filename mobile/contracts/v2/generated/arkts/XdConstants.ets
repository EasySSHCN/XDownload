// GENERATED — 勿手改，源：engine-api.v2.schema.json
// 源 SHA-256: engine-api.v2.schema.json bb314b4452a1f5c6a6e4f71bf6ca2a5a461241ffe799fdd81a5066735d774eb0
// 源 SHA-256: errors.v2.json 5b87708da9a27c377e79bfa5ef59be52f7b239494b2e5ca6609805a2afecc132
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 2
// 可空性约定: required 字段无 ?；required + nullable 使用 T | null；optional 字段使用 ?。
// 缺席 vs null: 可选字段缺席表示默认语义；显式 null 仅在该字段类型含 null 时合法。
import { EventType, RequestMethod } from './XdEnums';

// ---------- 契约常量 ----------
export const XD_CONTRACT_VERSION: number = 2;

export const XD_METHODS: RequestMethod[] = [
  RequestMethod.ENGINE_START,
  RequestMethod.ENGINE_INFO,
  RequestMethod.ENGINE_STOP,
  RequestMethod.TASK_ADD,
  RequestMethod.TASK_LIST,
  RequestMethod.TASK_GET,
  RequestMethod.TASK_ACTION,
  RequestMethod.TASK_SELECT_FILES,
  RequestMethod.TASK_UPDATE,
  RequestMethod.TASK_REORDER,
  RequestMethod.SETTINGS_GET,
  RequestMethod.SETTINGS_PATCH,
  RequestMethod.QUEUE_STATS,
  RequestMethod.EVENTS_RESYNC,
  RequestMethod.URL_PROBE,
];

export const XD_EVENT_TYPES: EventType[] = [
  EventType.ENGINE_STATE,
  EventType.QUEUE_STATS,
  EventType.TASK_UPSERT,
  EventType.TASK_REMOVED,
  EventType.TASK_NOTIFY,
  EventType.SETTINGS_CHANGED,
  EventType.ENGINE_WARNING,
];
