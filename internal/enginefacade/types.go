package enginefacade

import "strings"

// Engine states (schema EngineState).
const (
	StateStarting = "starting"
	StateRunning  = "running"
	StateDegraded = "degraded"
	StateStopping = "stopping"
	StateStopped  = "stopped"
)

// Task states (schema TaskState).
const (
	TaskWaiting     = "waiting"
	TaskConnecting  = "connecting"
	TaskDownloading = "downloading"
	TaskPaused      = "paused"
	TaskVerifying   = "verifying"
	TaskCompleted   = "completed"
	TaskFailed      = "failed"
)

// Task kinds (schema TaskKind).  P1 produced http only; W-13 enables hls
// (explicit kind=hls or a .m3u8 playlist URL). ftp/bt/magnet remain reserved.
const (
	KindHTTP   = "http"
	KindFTP    = "ftp"
	KindHLS    = "hls"
	KindBT     = "bt"
	KindMagnet = "magnet"
)

// Contract versions reported by engine.info. The legacy constants stay at 1
// for the not-yet-migrated C ABI path (S3); the v2 envelope dispatcher reports
// ContractVersionV2/MinClientVersionV2 and never serves v1 requests.
const (
	ContractVersion     = 1
	MinClientVersion    = 1
	ContractVersionV2   = 2
	MinClientVersionV2  = 2
	ABIVersion          = 1
	DefaultVersion      = "2.0.0-p1-w06"
)

// TaskSummary is the contract model (schema $defs.TaskSummary).  All fields
// are always serialized; nullable fields use null.
type TaskSummary struct {
	ID             string `json:"id"`
	Rev            int    `json:"rev"`
	Kind           string `json:"kind"`
	State          string `json:"state"`
	Name           string `json:"name"`
	TotalBytes     *int64 `json:"totalBytes"`
	CompletedBytes int64  `json:"completedBytes"`
	SpeedBps       int64  `json:"speedBps"`
	EtaSec         *int64 `json:"etaSec"`
	Connections    int    `json:"connections"`
	TargetRef      string `json:"targetRef"`
	RelPath        string `json:"relPath"`
	Error          *Error `json:"error"`
	CreatedAt      int64  `json:"createdAt"`
	StartedAt      *int64 `json:"startedAt"`
	CompletedAt    *int64 `json:"completedAt"`
	// v2 optional fields (omitted in legacy v1 mode).
	LimitBps          *int64          `json:"limitBps,omitempty"`
	EffectiveLimitBps *int64          `json:"effectiveLimitBps,omitempty"`
	Checksum          *ChecksumStatus `json:"checksum,omitempty"`
	MetadataState     string          `json:"metadataState,omitempty"`
}

// ChecksumStatus mirrors v2 $defs.ChecksumStatus.
type ChecksumStatus struct {
	Algo     string  `json:"algo"`
	Expected string  `json:"expected"`
	Actual   *string `json:"actual"`
	Status   string  `json:"status"`
	Reason   string  `json:"reason,omitempty"`
}

// TaskDetail mirrors v2 $defs.TaskDetail (summary fields + optional blocks).
type TaskDetail struct {
	TaskSummary
	Files          *[]FileEntry       `json:"files,omitempty"`
	Peers          *[]PeerEntry       `json:"peers,omitempty"`
	ConnectionList *[]ConnectionEntry `json:"connectionList,omitempty"`
	Segments       *[]SegmentEntry    `json:"segments,omitempty"`
	Trackers       *[]TrackerEntry    `json:"trackers,omitempty"`
	AvgSpeedBps    *int64             `json:"avgSpeedBps,omitempty"`
	ElapsedSec     *int64             `json:"elapsedSec,omitempty"`
	SourceUrls     []string           `json:"sourceUrls,omitempty"`
	Truncated      []string           `json:"truncated,omitempty"`
	// S2b2 遗留项：BT/magnet 目录发布失败且私有 staging 完整时为 true
	// （task.action retrigger_publish 的资格面；其余任务缺席）。
	PublishRetryable *bool `json:"publishRetryable,omitempty"`
}

type FileEntry struct {
	Index          int    `json:"index"`
	Path           string `json:"path"`
	LengthBytes    int64  `json:"lengthBytes"`
	CompletedBytes int64  `json:"completedBytes"`
	Selected       bool   `json:"selected"`
}

type PeerEntry struct {
	Address          string   `json:"address"`
	Client           string   `json:"client,omitempty"`
	DownBps          int64    `json:"downBps"`
	UpBps            int64    `json:"upBps"`
	ProgressPermille *int     `json:"progressPermille,omitempty"`
	Flags            []string `json:"flags,omitempty"`
}

type ConnectionEntry struct {
	ID      string `json:"id"`
	URL     string `json:"url,omitempty"`
	Remote  string `json:"remote,omitempty"`
	State   string `json:"state"`
	DownBps int64  `json:"downBps"`
	UpBps   int64  `json:"upBps"`
	Source  string `json:"source,omitempty"`
}

type SegmentEntry struct {
	Index          int    `json:"index"`
	StartByte      int64  `json:"startByte"`
	EndByte        int64  `json:"endByte"`
	CompletedBytes int64  `json:"completedBytes"`
	State          string `json:"state"`
}

type TrackerEntry struct {
	URL       string `json:"url"`
	State     string `json:"state"`
	Peers     *int   `json:"peers,omitempty"`
	Seeds     *int   `json:"seeds,omitempty"`
	LastError string `json:"lastError,omitempty"`
}

type TaskMutationResult struct {
	Task TaskSummary `json:"task"`
}

type TaskReorderResult struct {
	OK bool `json:"ok"`
}

type ProbeResult struct {
	Kind         string  `json:"kind"`
	ContentType  *string `json:"contentType"`
	StatusCode   *int    `json:"statusCode"`
	FinalURL     *string `json:"finalUrl"`
	TotalBytes   *int64  `json:"totalBytes"`
	FileNameHint *string `json:"fileNameHint"`
	ProbedAt     int64   `json:"probedAt"`
}

// QueueStats is schema $defs.QueueStats.
type QueueStats struct {
	Active      int   `json:"active"`
	Waiting     int   `json:"waiting"`
	Paused      int   `json:"paused"`
	SpeedBps    int64 `json:"speedBps"`
	SessionDown int64 `json:"sessionDown"`
	SessionUp   int64 `json:"sessionUp"`
}

// SettingsValues is the minimal settings key set (schema $defs.SettingsValues).
type SettingsValues struct {
	DefaultTargetRef   string `json:"defaultTargetRef"`
	DefaultRelDir      string `json:"defaultRelDir"`
	Conflict           string `json:"conflict"`
	MaxConcurrent      int    `json:"maxConcurrent"`
	ConnectionsPerTask int    `json:"connectionsPerTask"`
	GlobalLimitBps     int64  `json:"globalLimitBps"`
}

// SettingsGetResult / SettingsPatchResult share this shape.
type SettingsResult struct {
	Rev    int            `json:"rev"`
	Values SettingsValues `json:"values"`
}

// EngineInfoResult is schema $defs.EngineInfoResult.
type EngineInfoResult struct {
	Version          string   `json:"version"`
	Abi              int      `json:"abi"`
	Caps             []string `json:"caps"`
	SessionSeq       uint64   `json:"sessionSeq"`
	ContractVersion  int      `json:"contractVersion"`
	MinClientVersion int      `json:"minClientVersion"`
}

type EngineStartResult struct {
	State string `json:"state"`
}

type EngineStopResult struct {
	State string `json:"state"`
}

type TaskAddItem struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Name  string `json:"name,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

type TaskAddResult struct {
	Tasks []TaskAddItem `json:"tasks"`
}

type TaskListResult struct {
	Items      []TaskSummary `json:"items"`
	Total      int           `json:"total"`
	Rev        int           `json:"rev"`
	NextCursor *string       `json:"nextCursor"`
}

type TaskActionItemResult struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Error *Error `json:"error,omitempty"`
}

type TaskActionResult struct {
	Results []TaskActionItemResult `json:"results"`
}

type EventsResyncResult struct {
	SessionSeq  uint64        `json:"sessionSeq"`
	Seq         uint64        `json:"seq"`
	Tasks       []TaskSummary `json:"tasks"`
	Stats       QueueStats    `json:"stats"`
	SettingsRev int           `json:"settingsRev"`
	Reset       bool          `json:"reset"`
}

// Event is the wire event envelope (schema $defs.Event).
type Event struct {
	V         int    `json:"v"`
	Seq       uint64 `json:"seq"`
	Ts        int64  `json:"ts"`
	Type      string `json:"type"`
	Coalesced bool   `json:"coalesced,omitempty"`
	Data      any    `json:"data"`
}

type engineStateEventData struct {
	State string `json:"state"`
}

type taskUpsertEventData struct {
	Task    TaskSummary `json:"task"`
	Changed []string    `json:"changed"`
}

type taskRemovedEventData struct {
	ID string `json:"id"`
}

type taskNotifyEventData struct {
	ID   string  `json:"id"`
	Kind string  `json:"kind"`
	Code *string `json:"code,omitempty"`
}

type settingsChangedEventData struct {
	Rev     int      `json:"rev"`
	Changed []string `json:"changed"`
}

// allTaskFields lists TaskSummary field names in schema order, excluding the
// derived "rev" field.  Used as the changed[] set when a task first appears.
func allTaskFields() []string {
	return []string{
		"id", "kind", "state", "name", "totalBytes", "completedBytes",
		"speedBps", "etaSec", "connections", "targetRef", "relPath",
		"error", "createdAt", "startedAt", "completedAt",
	}
}

func allTaskFieldsV2() []string {
	return append(allTaskFields(),
		"limitBps", "effectiveLimitBps", "checksum", "metadataState")
}

func containsField(fields []string, want string) bool {
	for _, f := range fields {
		if f == want {
			return true
		}
	}
	return false
}

// validSet returns true when v is one of allowed.
func validSet(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

func isHTTPURL(u string) bool {
	l := strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}
