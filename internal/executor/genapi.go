package executor

import "epsgen/internal/genapi"

type (
	LoadJobConfig    = genapi.LoadJobConfig
	SourceConfig     = genapi.SourceConfig
	ReceiverConfig   = genapi.ReceiverConfig
	SenderConfig     = genapi.SenderConfig
	GenerationConfig = genapi.GenerationConfig
	TemplateConfig   = genapi.TemplateConfig

	Config         = genapi.Config
	Thresholds     = genapi.Thresholds
	Schedule       = genapi.Schedule
	ScheduleWindow = genapi.ScheduleWindow
	Verdict        = genapi.Verdict
	Status         = genapi.Status
	StartOptions   = genapi.StartOptions

	ErrorReceiver = genapi.ErrorReceiver
	ErrorSource   = genapi.ErrorSource
	ErrorSample   = genapi.ErrorSample
	ErrorSummary  = genapi.ErrorSummary
	StatsSnapshot = genapi.StatsSnapshot

	StartRequest       = genapi.StartRequest
	WorkerStatus       = genapi.WorkerStatus
	WorkerCapabilities = genapi.WorkerCapabilities
	AssignmentStatus   = genapi.AssignmentStatus
	GenerationStats    = genapi.GenerationStats

	Lease            = genapi.Lease
	LeaseRequest     = genapi.LeaseRequest
	LeaseResponse    = genapi.LeaseResponse
	LeaseStatus      = genapi.LeaseStatus
	LeasedAssignment = genapi.LeasedAssignment
	ResizeRequest    = genapi.ResizeRequest
)

const (
	DefaultLeaseTTL   = genapi.DefaultLeaseTTL
	DefaultLeaseRenew = genapi.DefaultLeaseRenew
	MinLeaseTTL       = genapi.MinLeaseTTL
	MaxLeaseTTL       = genapi.MaxLeaseTTL
	MinLeaseRenew     = genapi.MinLeaseRenew
	MaxLeaseRenew     = genapi.MaxLeaseRenew

	StopReasonRequested    = genapi.StopReasonRequested
	StopReasonCompleted    = genapi.StopReasonCompleted
	StopReasonLeaseExpired = genapi.StopReasonLeaseExpired
	StopReasonLeaseRevoked = genapi.StopReasonLeaseRevoked
)

var (
	ErrAssignmentNotFound = genapi.ErrAssignmentNotFound
	ErrLeaseRequired      = genapi.ErrLeaseRequired
	ErrLeaseStale         = genapi.ErrLeaseStale
	ErrEpochMismatch      = genapi.ErrEpochMismatch
)

var (
	SourceEPS             = genapi.SourceEPS
	SetSourceEPS          = genapi.SetSourceEPS
	SourceProtocol        = genapi.SourceProtocol
	SourceTemplateGroup   = genapi.SourceTemplateGroup
	SourceTemplateName    = genapi.SourceTemplateName
	SourceTemplateBody    = genapi.SourceTemplateBody
	SetSourceTemplateBody = genapi.SetSourceTemplateBody
	SourceKind            = genapi.SourceKind
	SourcesRate           = genapi.SourcesRate
	SourcesRateCeil       = genapi.SourcesRateCeil
	SourcesHaveEPS        = genapi.SourcesHaveEPS
	PreviewSources        = genapi.PreviewSources
	ErrorSourceOf         = genapi.ErrorSourceOf

	EvaluateSLA             = genapi.EvaluateSLA
	PlannedRate             = genapi.PlannedRate
	LoadJobConfigFromConfig = genapi.LoadJobConfigFromConfig

	SendLatencyBounds = genapi.SendLatencyBounds
)
