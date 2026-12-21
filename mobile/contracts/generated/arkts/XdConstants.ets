// GENERATED — 勿手改，源：engine-api.schema.json
// 源 SHA-256: engine-api.schema.json 5415f0070b43b214ce325ba52bd9491942acad6d8c3a06e64cd9cb60e3721144
// 源 SHA-256: errors.json 1acfef51b45ca4b688d0b46916c7932f5094cd2bd4e0772c1d921562595a0a68
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 1
// 可空性约定: required 字段无 ?；required + nullable 使用 T | null；optional 字段使用 ?。
// 缺席 vs null: 可选字段缺席表示默认语义；显式 null 仅在该字段类型含 null 时合法。
import { EventType, RequestMethod } from './XdEnums';

// ---------- 契约常量 ----------
export const XD_CONTRACT_VERSION: number = 1;

export const XD_METHODS: RequestMethod[] = [
  RequestMethod.ENGINE_START,
  RequestMethod.ENGINE_INFO,
  RequestMethod.ENGINE_STOP,
  RequestMethod.TASK_ADD,
  RequestMethod.TASK_LIST,
  RequestMethod.TASK_GET,
  RequestMethod.TASK_ACTION,
  RequestMethod.SETTINGS_GET,
  RequestMethod.SETTINGS_PATCH,
  RequestMethod.QUEUE_STATS,
  RequestMethod.EVENTS_RESYNC,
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
