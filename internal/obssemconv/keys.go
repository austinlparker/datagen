// Package obssemconv centralizes every OpenTelemetry semantic-convention
// attribute key the generator emits. Keeping them in one place means a semantic
// convention bump (or a GenAI rename, which happens often) is a one-file change.
//
// Two sets are versioned independently on purpose:
//   - The STABLE set (resource, HTTP, DB, messaging) tracks semconv v1.42.0.
//   - The GENAI set tracks the separate, still-evolving GenAI conventions.
package obssemconv

import "go.opentelemetry.io/otel/attribute"

// SchemaURL is emitted on every Resource so backends know which convention
// version the data conforms to.
const SchemaURL = "https://opentelemetry.io/schemas/1.42.0"

// Resource attribute keys.
const (
	ServiceName           = "service.name"
	ServiceVersion        = "service.version"
	ServiceNamespace      = "service.namespace"
	ServiceInstanceID     = "service.instance.id"
	DeploymentEnvironment = "deployment.environment.name"
	HostName              = "host.name"
	HostArch              = "host.arch"
	OSType                = "os.type"
	K8sNamespaceName      = "k8s.namespace.name"
	K8sDeploymentName     = "k8s.deployment.name"
	K8sPodName            = "k8s.pod.name"
	TelemetrySDKName      = "telemetry.sdk.name"
	TelemetrySDKLanguage  = "telemetry.sdk.language"
)

// Common cross-cutting attribute keys.
const (
	ErrorType     = "error.type"
	ExceptionType = "exception.type"
	ExceptionMsg  = "exception.message"
	ExceptionTrc  = "exception.stacktrace"
	ExceptionEsc  = "exception.escaped"
	UserID        = "user.id"
	SessionID     = "session.id"
	CloudRegion   = "cloud.region"
	// SyntheticMarker tags every generated event so synthetic data is trivially
	// filterable in the backend.
	SyntheticMarker = "datagen.synthetic"
	ScenarioName    = "datagen.scenario"
)

// HTTP semantic conventions (stable, v1.42 names — NOT the deprecated
// http.method / http.status_code / net.peer.* forms).
const (
	HTTPRequestMethod      = "http.request.method"
	HTTPResponseStatusCode = "http.response.status_code"
	HTTPRoute              = "http.route"
	URLPath                = "url.path"
	URLFull                = "url.full"
	URLScheme              = "url.scheme"
	ServerAddress          = "server.address"
	ServerPort             = "server.port"
	ClientAddress          = "client.address"
	UserAgentOriginal      = "user_agent.original"
)

// Database semantic conventions (stable, v1.42 names — NOT db.system /
// db.statement / db.name).
const (
	DBSystemName       = "db.system.name"
	DBNamespace        = "db.namespace"
	DBQueryText        = "db.query.text"
	DBQuerySummary     = "db.query.summary"
	DBOperationName    = "db.operation.name"
	DBCollectionName   = "db.collection.name"
	DBResponseRows     = "db.response.returned_rows"
	DBOperationBatchSz = "db.operation.batch.size"
)

// Messaging semantic conventions.
const (
	MessagingSystem          = "messaging.system"
	MessagingDestinationName = "messaging.destination.name"
	MessagingOperationType   = "messaging.operation.type"
	MessagingMessageID       = "messaging.message.id"
	MessagingConsumerLag     = "messaging.kafka.consumer.lag" // gauge-friendly custom key
)

// GenAI semantic conventions (Development status — these churn; current names:
// gen_ai.provider.name NOT gen_ai.system; input_tokens/output_tokens NOT
// prompt/completion).
const (
	GenAIProviderName      = "gen_ai.provider.name"
	GenAIOperationName     = "gen_ai.operation.name"
	GenAIRequestModel      = "gen_ai.request.model"
	GenAIResponseModel     = "gen_ai.response.model"
	GenAIResponseID        = "gen_ai.response.id"
	GenAIResponseFinish    = "gen_ai.response.finish_reasons"
	GenAIUsageInputTokens  = "gen_ai.usage.input_tokens"
	GenAIUsageOutputTokens = "gen_ai.usage.output_tokens"
	GenAIUsageCacheRead    = "gen_ai.usage.cache_read.input_tokens"
	GenAIRequestMaxTokens  = "gen_ai.request.max_tokens"
	GenAIRequestTemp       = "gen_ai.request.temperature"
	GenAIConversationID    = "gen_ai.conversation.id"
	GenAIAgentName         = "gen_ai.agent.name"
	GenAIToolName          = "gen_ai.tool.name"
	GenAIToolCallID        = "gen_ai.tool.call.id"
	GenAIToolType          = "gen_ai.tool.type"
)

// GraphQL semantic conventions.
const (
	GraphQLOperationName = "graphql.operation.name"
	GraphQLOperationType = "graphql.operation.type"
	GraphQLFieldName     = "graphql.field.name"
)

// CI/CD semantic conventions (emerging cicd.* namespace).
const (
	CICDPipelineName     = "cicd.pipeline.name"
	CICDPipelineRunID    = "cicd.pipeline.run.id"
	CICDPipelineRunState = "cicd.pipeline.run.state"
	CICDTaskName         = "cicd.pipeline.task.name"
	CICDWorkerName       = "cicd.worker.name"
	VCSRefHeadName       = "vcs.ref.head.name"
	VCSChangeID          = "vcs.change.id"
)

// Metric instrument names. Trace-derived RED metrics reuse the standard
// instrument names so they read like real instrumentation in the backend.
const (
	MetricHTTPServerDuration = "http.server.request.duration"
	MetricHTTPClientDuration = "http.client.request.duration"
	MetricHTTPActiveRequests = "http.server.active_requests"
	MetricDBClientDuration   = "db.client.operation.duration"
	MetricGenAITokenUsage    = "gen_ai.client.token.usage"
	MetricGenAIOpDuration    = "gen_ai.client.operation.duration"
	MetricMessagingSent      = "messaging.client.sent.messages"
	MetricKafkaConsumerLag   = "messaging.kafka.consumer.lag"
	MetricProcessMemory      = "process.memory.usage"
	MetricQueueDepth         = "queue.depth"
)

// Bucket boundaries (seconds) recommended by the HTTP semconv for duration
// histograms.
var HTTPDurationBucketsSec = []float64{
	0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10,
}

// TokenUsageBuckets are the GenAI spec's verbatim token-usage histogram
// boundaries.
var TokenUsageBuckets = []float64{
	1, 4, 16, 64, 256, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864,
}

// Str is a tiny helper so call sites read cleanly:
// obssemconv.Str(obssemconv.HTTPRoute, "/checkout").
func Str(key, val string) attribute.KeyValue { return attribute.String(key, val) }

// Int is the int64 sibling of Str.
func Int(key string, val int) attribute.KeyValue { return attribute.Int(key, val) }
