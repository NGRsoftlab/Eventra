package loadjob

import (
	"encoding/json"
	"time"

	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
	loadjobusecase "epsgen/internal/usecase/loadjob"
)

type SummaryView struct {
	ID               int64                   `json:"id"`
	Name             string                  `json:"name"`
	State            string                  `json:"state"`
	RuntimeJobID     string                  `json:"runtime_job_id,omitempty"`
	ExecutorHostID   int64                   `json:"executor_host_id,omitempty"`
	ExecutorHostName string                  `json:"executor_host_name,omitempty"`
	ExecutorMode     string                  `json:"executor_mode,omitempty"`
	ExecutorHostIDs  []int64                 `json:"executor_host_ids,omitempty"`
	ExecutorHosts    []string                `json:"executor_hosts,omitempty"`
	FolderID         int64                   `json:"folder_id,omitempty"`
	Running          bool                    `json:"running"`
	Target           string                  `json:"target"`
	TargetDetails    []string                `json:"target_details,omitempty"`
	PlannedRate      float64                 `json:"planned_rate"`
	Sources          int                     `json:"sources"`
	Workers          int                     `json:"workers"`
	Generated        uint64                  `json:"generated"`
	Sent             uint64                  `json:"sent"`
	Dropped          uint64                  `json:"dropped"`
	Errors           uint64                  `json:"errors"`
	LastError        string                  `json:"last_error,omitempty"`
	RuntimeHealth    string                  `json:"runtime_health,omitempty"`
	ErrorSummary     []executor.ErrorSummary `json:"error_summary,omitempty"`
	Verdict          *executor.Verdict       `json:"verdict,omitempty"`
	Duration         string                  `json:"duration,omitempty"`
	MaxEvents        uint64                  `json:"max_events,omitempty"`
	Protocol         string                  `json:"protocol,omitempty"`
	Transport        string                  `json:"transport,omitempty"`
	TemplateName     string                  `json:"template_name,omitempty"`
	CreatedAt        string                  `json:"created_at"`
	UpdatedAt        string                  `json:"updated_at"`
	StartedAt        string                  `json:"started_at,omitempty"`
	StoppedAt        string                  `json:"stopped_at,omitempty"`
}

type JobView struct {
	ID               int64                   `json:"id"`
	Name             string                  `json:"name"`
	Config           executor.Config         `json:"config"`
	State            string                  `json:"state"`
	RuntimeJobID     string                  `json:"runtime_job_id,omitempty"`
	ExecutorHostID   int64                   `json:"executor_host_id,omitempty"`
	ExecutorHostName string                  `json:"executor_host_name,omitempty"`
	ExecutorMode     string                  `json:"executor_mode,omitempty"`
	ExecutorHostIDs  []int64                 `json:"executor_host_ids,omitempty"`
	ExecutorHosts    []string                `json:"executor_hosts,omitempty"`
	FolderID         int64                   `json:"folder_id,omitempty"`
	Running          bool                    `json:"running"`
	Target           string                  `json:"target"`
	TargetDetails    []string                `json:"target_details,omitempty"`
	PlannedRate      float64                 `json:"planned_rate"`
	Sources          int                     `json:"sources"`
	Workers          int                     `json:"workers"`
	Generated        uint64                  `json:"generated"`
	Sent             uint64                  `json:"sent"`
	Dropped          uint64                  `json:"dropped"`
	Errors           uint64                  `json:"errors"`
	LastError        string                  `json:"last_error,omitempty"`
	RuntimeHealth    string                  `json:"runtime_health,omitempty"`
	ErrorSamples     []executor.ErrorSample  `json:"error_samples,omitempty"`
	ErrorSummary     []executor.ErrorSummary `json:"error_summary,omitempty"`
	Verdict          *executor.Verdict       `json:"verdict,omitempty"`
	CreatedAt        string                  `json:"created_at"`
	UpdatedAt        string                  `json:"updated_at"`
	StartedAt        string                  `json:"started_at,omitempty"`
	StoppedAt        string                  `json:"stopped_at,omitempty"`
}

type ExecutorOptionView struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	Available      bool     `json:"available"`
	WireInterfaces []string `json:"wire_interfaces,omitempty"`
}

type ExecutorListResponse struct {
	Items []ExecutorOptionView `json:"items"`
	Count int                  `json:"count"`
}

type ListResponse struct {
	Items []SummaryView `json:"items"`
	Count int           `json:"count"`
}

type ItemResponse struct {
	Item JobView `json:"item"`
}

type ActionResponse struct {
	Status       string `json:"status"`
	Action       string `json:"action"`
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	State        string `json:"state"`
	Running      bool   `json:"running"`
	RuntimeJobID string `json:"runtime_job_id,omitempty"`
}

type StopAllResponse struct {
	Status  string   `json:"status"`
	Stopped int      `json:"stopped"`
	Errors  []string `json:"errors,omitempty"`
}

type Request struct {
	Name            string          `json:"name"`
	Config          executor.Config `json:"config"`
	ExecutorHostID  int64           `json:"executor_host_id,omitempty"`
	ExecutorMode    string          `json:"executor_mode,omitempty"`
	ExecutorHostIDs []int64         `json:"executor_host_ids,omitempty"`
}

type PreviewRequest struct {
	Config executor.Config `json:"config"`
	Count  int             `json:"count"`
}

type PreviewSavedRequest struct {
	Count int `json:"count"`
}

type SendOneRequest struct {
	Name           string          `json:"name"`
	Config         executor.Config `json:"config"`
	SourceIndex    int             `json:"source_index"`
	ExecutorHostID int64           `json:"executor_host_id,omitempty"`
}

type SendOneResponse struct {
	Status string `json:"status"`
	Sent   bool   `json:"sent"`
}

type SendBatchRequest struct {
	Name           string          `json:"name"`
	Config         executor.Config `json:"config"`
	SourceIndex    int             `json:"source_index"`
	Count          int             `json:"count"`
	ExecutorHostID int64           `json:"executor_host_id,omitempty"`
}

type SendBatchResponse struct {
	Status string `json:"status"`
	Sent   int    `json:"sent"`
}

type PreviewItem struct {
	Payload   string `json:"payload"`
	WireBytes int    `json:"wire_bytes,omitempty"`
}

type PreviewResponse struct {
	Items []PreviewItem `json:"items"`
	Count int           `json:"count"`
}

type RunDeltaView struct {
	SentPct              float64 `json:"sent_pct"`
	ErrorsPct            float64 `json:"errors_pct"`
	DroppedPct           float64 `json:"dropped_pct"`
	DurationPct          float64 `json:"duration_pct"`
	PreviousRuntimeJobID string  `json:"previous_runtime_job_id,omitempty"`
}

type RunView struct {
	ID           int64           `json:"id"`
	LoadJobID    int64           `json:"load_job_id"`
	RuntimeJobID string          `json:"runtime_job_id"`
	PlannedRate  float64         `json:"planned_rate"`
	Generated    uint64          `json:"generated"`
	Sent         uint64          `json:"sent"`
	Dropped      uint64          `json:"dropped"`
	Errors       uint64          `json:"errors"`
	LastError    string          `json:"last_error,omitempty"`
	Verdict      json.RawMessage `json:"verdict,omitempty" swaggertype:"object"`
	Hosts        []string        `json:"hosts,omitempty"`
	StartedAt    time.Time       `json:"started_at"`
	StoppedAt    time.Time       `json:"stopped_at"`
	CreatedAt    time.Time       `json:"created_at"`
	Delta        *RunDeltaView   `json:"delta,omitempty"`
}

type RunListResponse struct {
	Items []RunView `json:"items"`
	Count int       `json:"count"`
}

type RunErrorView struct {
	ID              int64     `json:"id"`
	RunID           int64     `json:"run_id"`
	SourceName      string    `json:"source_name"`
	SourceType      string    `json:"source_type"`
	ErrorType       string    `json:"error_type"`
	Count           uint64    `json:"count"`
	FirstSeen       time.Time `json:"first_seen"`
	LastSeen        time.Time `json:"last_seen"`
	MaxPayloadBytes int       `json:"max_payload_bytes"`
	CreatedAt       time.Time `json:"created_at,omitempty"`
}

type RunErrorListResponse struct {
	Items []RunErrorView `json:"items"`
	Count int            `json:"count"`
}

type ErrorStatView struct {
	SourceName string    `json:"source_name"`
	SourceType string    `json:"source_type"`
	ErrorType  string    `json:"error_type"`
	Count      uint64    `json:"count"`
	Runs       int       `json:"runs"`
	FirstSeen  time.Time `json:"first_seen"`
	LastSeen   time.Time `json:"last_seen"`
}

type ErrorStatsResponse struct {
	Items []ErrorStatView `json:"items"`
	Count int             `json:"count"`
}

func JobViewOf(view domainloadjob.View) JobView {
	return JobView{
		ID:               view.ID,
		Name:             view.Name,
		Config:           view.Config,
		State:            view.State,
		RuntimeJobID:     view.RuntimeJobID,
		ExecutorHostID:   view.ExecutorHostID,
		ExecutorHostName: view.ExecutorHostName,
		ExecutorMode:     view.ExecutorMode,
		ExecutorHostIDs:  view.ExecutorHostIDs,
		ExecutorHosts:    view.ExecutorHosts,
		FolderID:         view.FolderID,
		Running:          view.Running,
		Target:           view.Target,
		TargetDetails:    view.TargetDetails,
		PlannedRate:      view.PlannedRate,
		Sources:          view.Sources,
		Workers:          view.Workers,
		Generated:        view.Generated,
		Sent:             view.Sent,
		Dropped:          view.Dropped,
		Errors:           view.Errors,
		LastError:        view.LastError,
		RuntimeHealth:    view.RuntimeHealth,
		ErrorSamples:     view.ErrorSamples,
		ErrorSummary:     view.ErrorSummary,
		Verdict:          view.Verdict,
		CreatedAt:        view.CreatedAt,
		UpdatedAt:        view.UpdatedAt,
		StartedAt:        view.StartedAt,
		StoppedAt:        view.StoppedAt,
	}
}

func SummaryViews(items []domainloadjob.Summary) []SummaryView {
	result := make([]SummaryView, 0, len(items))
	for _, item := range items {
		result = append(result, SummaryViewOf(item))
	}
	return result
}

func SummaryViewOf(item domainloadjob.Summary) SummaryView {
	return SummaryView{
		ID:               item.ID,
		Name:             item.Name,
		State:            item.State,
		RuntimeJobID:     item.RuntimeJobID,
		ExecutorHostID:   item.ExecutorHostID,
		ExecutorHostName: item.ExecutorHostName,
		ExecutorMode:     item.ExecutorMode,
		ExecutorHostIDs:  item.ExecutorHostIDs,
		ExecutorHosts:    item.ExecutorHosts,
		FolderID:         item.FolderID,
		Running:          item.Running,
		Target:           item.Target,
		TargetDetails:    item.TargetDetails,
		PlannedRate:      item.PlannedRate,
		Sources:          item.Sources,
		Workers:          item.Workers,
		Generated:        item.Generated,
		Sent:             item.Sent,
		Dropped:          item.Dropped,
		Errors:           item.Errors,
		LastError:        item.LastError,
		RuntimeHealth:    item.RuntimeHealth,
		ErrorSummary:     item.ErrorSummary,
		Verdict:          item.Verdict,
		Duration:         item.Duration,
		MaxEvents:        item.MaxEvents,
		Protocol:         item.Protocol,
		Transport:        item.Transport,
		TemplateName:     item.TemplateName,
		CreatedAt:        item.CreatedAt,
		UpdatedAt:        item.UpdatedAt,
		StartedAt:        item.StartedAt,
		StoppedAt:        item.StoppedAt,
	}
}

func ActionResponseOf(action string, view domainloadjob.View) ActionResponse {
	return ActionResponse{
		Status:       "ok",
		Action:       action,
		ID:           view.ID,
		Name:         view.Name,
		State:        view.State,
		Running:      view.Running,
		RuntimeJobID: view.RuntimeJobID,
	}
}

func ExecutorOptionViews(options []domainloadjob.ExecutorOption) []ExecutorOptionView {
	items := make([]ExecutorOptionView, 0, len(options))
	for _, option := range options {
		items = append(items, ExecutorOptionView{ID: option.ID, Name: option.Name, Available: option.Available, WireInterfaces: option.WireInterfaces})
	}
	return items
}

func RunViews(runs []loadjobusecase.RunView) []RunView {
	items := make([]RunView, 0, len(runs))
	for _, item := range runs {
		view := RunView{
			ID:           item.Run.ID,
			LoadJobID:    item.Run.LoadJobID,
			RuntimeJobID: item.Run.RuntimeJobID,
			PlannedRate:  item.Run.PlannedRate,
			Generated:    item.Run.Generated,
			Sent:         item.Run.Sent,
			Dropped:      item.Run.Dropped,
			Errors:       item.Run.Errors,
			LastError:    item.Run.LastError,
			Verdict:      item.Run.Verdict,
			Hosts:        item.Run.Hosts,
			StartedAt:    item.Run.StartedAt,
			StoppedAt:    item.Run.StoppedAt,
			CreatedAt:    item.Run.CreatedAt,
		}
		if item.Delta != nil {
			view.Delta = &RunDeltaView{
				SentPct:              item.Delta.SentPct,
				ErrorsPct:            item.Delta.ErrorsPct,
				DroppedPct:           item.Delta.DroppedPct,
				DurationPct:          item.Delta.DurationPct,
				PreviousRuntimeJobID: item.Delta.PreviousRuntimeJobID,
			}
		}
		items = append(items, view)
	}
	return items
}

func PreviewResponseOf(payloads []domainloadjob.PreviewPayload) PreviewResponse {
	items := make([]PreviewItem, 0, len(payloads))
	for _, payload := range payloads {
		items = append(items, PreviewItem{Payload: payload.Payload, WireBytes: payload.WireBytes})
	}
	return PreviewResponse{Items: items, Count: len(items)}
}

func runErrorViews(items []domainloadjob.RunError) []RunErrorView {
	result := make([]RunErrorView, 0, len(items))
	for _, item := range items {
		result = append(result, RunErrorView{
			ID:              item.ID,
			RunID:           item.RunID,
			SourceName:      item.SourceName,
			SourceType:      item.SourceType,
			ErrorType:       item.ErrorType,
			Count:           item.Count,
			FirstSeen:       item.FirstSeen,
			LastSeen:        item.LastSeen,
			MaxPayloadBytes: item.MaxPayloadBytes,
			CreatedAt:       item.CreatedAt,
		})
	}
	return result
}

func errorStatViews(items []domainloadjob.ErrorStat) []ErrorStatView {
	result := make([]ErrorStatView, 0, len(items))
	for _, item := range items {
		result = append(result, ErrorStatView{
			SourceName: item.SourceName,
			SourceType: item.SourceType,
			ErrorType:  item.ErrorType,
			Count:      item.Count,
			Runs:       item.Runs,
			FirstSeen:  item.FirstSeen,
			LastSeen:   item.LastSeen,
		})
	}
	return result
}

type PlacementLeaseView struct {
	Holder      string `json:"holder"`
	RemainingMS int64  `json:"remaining_ms"`
	TTLMS       int64  `json:"ttl_ms"`
	Expired     bool   `json:"expired"`
}

type PlacementNodeView struct {
	HostID           int64               `json:"host_id"`
	Name             string              `json:"name"`
	Healthy          bool                `json:"healthy"`
	Fenceable        bool                `json:"fenceable"`
	Resizable        bool                `json:"resizable"`
	Quarantined      bool                `json:"quarantined"`
	QuarantinedUntil *time.Time          `json:"quarantined_until,omitempty"`
	Draining         bool                `json:"draining"`
	DrainedAt        *time.Time          `json:"drained_at,omitempty"`
	HealthySince     *time.Time          `json:"healthy_since,omitempty"`
	UnhealthySince   *time.Time          `json:"unhealthy_since,omitempty"`
	FencedAt         *time.Time          `json:"fenced_at,omitempty"`
	Lease            *PlacementLeaseView `json:"lease,omitempty"`
	Slices           int                 `json:"slices"`
	PlannedEPS       float64             `json:"planned_eps"`
	ActualEPS        float64             `json:"actual_eps"`
}

type PlacementSliceView struct {
	Slot       int       `json:"slot"`
	RuntimeID  string    `json:"runtime_id"`
	HostID     int64     `json:"host_id"`
	HostName   string    `json:"host_name"`
	State      string    `json:"state"`
	Epoch      int64     `json:"epoch"`
	Rate       float64   `json:"rate"`
	ActualEPS  float64   `json:"actual_eps"`
	Running    bool      `json:"running"`
	StopReason string    `json:"stop_reason,omitempty"`
	Sent       uint64    `json:"sent"`
	Errors     uint64    `json:"errors"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type PlacementJobView struct {
	ID           int64                `json:"id"`
	Name         string               `json:"name"`
	Mode         string               `json:"mode"`
	RuntimeJobID string               `json:"runtime_job_id"`
	State        string               `json:"state"`
	TotalRate    float64              `json:"total_rate"`
	ActualEPS    float64              `json:"actual_eps"`
	ClosedSent   uint64               `json:"closed_sent"`
	ClosedErrors uint64               `json:"closed_errors"`
	Slices       []PlacementSliceView `json:"slices"`
}

type PlacementEventView struct {
	ID           int64     `json:"id"`
	JobID        int64     `json:"job_id"`
	RuntimeJobID string    `json:"runtime_job_id"`
	At           time.Time `json:"at"`
	Kind         string    `json:"kind"`
	Slot         *int      `json:"slot,omitempty"`
	FromHost     string    `json:"from_host,omitempty"`
	ToHost       string    `json:"to_host,omitempty"`
	Rate         float64   `json:"rate,omitempty"`
	Reason       string    `json:"reason,omitempty"`
}

type PlacementResponse struct {
	GeneratedAt time.Time            `json:"generated_at"`
	Nodes       []PlacementNodeView  `json:"nodes"`
	Jobs        []PlacementJobView   `json:"jobs"`
	Events      []PlacementEventView `json:"events"`
}

func optionalTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	utc := value.UTC()
	return &utc
}

func placementResponse(overview domainloadjob.PlacementOverview, label func(int64) string) PlacementResponse {
	response := PlacementResponse{
		GeneratedAt: overview.GeneratedAt,
		Nodes:       make([]PlacementNodeView, 0, len(overview.Nodes)),
		Jobs:        make([]PlacementJobView, 0, len(overview.Jobs)),
		Events:      make([]PlacementEventView, 0, len(overview.Events)),
	}
	for _, node := range overview.Nodes {
		view := PlacementNodeView{
			HostID:           node.HostID,
			Name:             node.Name,
			Healthy:          node.Healthy,
			Fenceable:        node.Fenceable,
			Resizable:        node.Resizable,
			Quarantined:      node.Quarantined,
			QuarantinedUntil: optionalTime(node.QuarantinedUntil),
			Draining:         node.Draining,
			DrainedAt:        optionalTime(node.DrainedAt),
			HealthySince:     optionalTime(node.HealthySince),
			UnhealthySince:   optionalTime(node.UnhealthySince),
			FencedAt:         optionalTime(node.FencedAt),
			Slices:           node.Slices,
			PlannedEPS:       node.PlannedEPS,
			ActualEPS:        node.ActualEPS,
		}
		if node.Lease != nil {
			view.Lease = &PlacementLeaseView{
				Holder:      node.Lease.Holder,
				RemainingMS: node.Lease.RemainingMS,
				TTLMS:       node.Lease.TTLMS,
				Expired:     node.Lease.Expired,
			}
		}
		response.Nodes = append(response.Nodes, view)
	}
	for _, job := range overview.Jobs {
		view := PlacementJobView{
			ID:           job.ID,
			Name:         job.Name,
			Mode:         job.Mode,
			RuntimeJobID: job.RuntimeJobID,
			State:        job.State,
			TotalRate:    job.TotalRate,
			ActualEPS:    job.ActualEPS,
			ClosedSent:   job.Closed.Sent,
			ClosedErrors: job.Closed.Errors,
			Slices:       make([]PlacementSliceView, 0, len(job.Slices)),
		}
		for _, slice := range job.Slices {
			view.Slices = append(view.Slices, PlacementSliceView{
				Slot:       slice.Slot,
				RuntimeID:  slice.RuntimeID,
				HostID:     slice.HostID,
				HostName:   slice.HostName,
				State:      slice.State,
				Epoch:      slice.Epoch,
				Rate:       slice.Rate,
				ActualEPS:  slice.ActualEPS,
				Running:    slice.Running,
				StopReason: slice.StopReason,
				Sent:       slice.Sent,
				Errors:     slice.Errors,
				UpdatedAt:  slice.UpdatedAt,
			})
		}
		response.Jobs = append(response.Jobs, view)
	}
	for _, event := range overview.Events {
		view := PlacementEventView{
			ID:           event.ID,
			JobID:        event.JobID,
			RuntimeJobID: event.RuntimeJobID,
			At:           event.At,
			Kind:         event.Kind,
			Slot:         event.Slot,
			Rate:         event.Rate,
			Reason:       event.Reason,
		}
		if event.FromHostID != nil {
			view.FromHost = label(*event.FromHostID)
		}
		if event.ToHostID != nil {
			view.ToHost = label(*event.ToHostID)
		}
		response.Events = append(response.Events, view)
	}
	return response
}

type DrainRequest struct {
	Draining bool `json:"draining"`
}

type FolderView struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type FolderListResponse struct {
	Items []FolderView `json:"items"`
	Count int          `json:"count"`
}

type FolderItemResponse struct {
	Item FolderView `json:"item"`
}

type FolderRequest struct {
	Name string `json:"name"`
}

type MoveJobsRequest struct {
	JobIDs []int64 `json:"job_ids"`
}

type MoveJobsResponse struct {
	Moved int64 `json:"moved"`
}

func folderView(folder domainloadjob.Folder) FolderView {
	return FolderView{ID: folder.ID, Name: folder.Name, CreatedAt: folder.CreatedAt, UpdatedAt: folder.UpdatedAt}
}

type PlacementAlertView struct {
	HostID int64  `json:"host_id"`
	Name   string `json:"name"`
	Reason string `json:"reason" enums:"offline,quarantined"`
}

type PlacementAlertsResponse struct {
	Total  int                  `json:"total"`
	Usable int                  `json:"usable"`
	Alerts []PlacementAlertView `json:"alerts"`
}

func placementAlertsResponse(summary domainloadjob.PlacementAlerts) PlacementAlertsResponse {
	response := PlacementAlertsResponse{
		Total:  summary.Total,
		Usable: summary.Usable,
		Alerts: make([]PlacementAlertView, 0, len(summary.Alerts)),
	}
	for _, alert := range summary.Alerts {
		response.Alerts = append(response.Alerts, PlacementAlertView{HostID: alert.HostID, Name: alert.Name, Reason: alert.Reason})
	}
	return response
}
