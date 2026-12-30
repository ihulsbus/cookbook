package models

import "time"

type Config struct {
	Global   GlobalConfig
	Cors     CorsConfig
	Oauth    OauthConfig
	Database DatabaseConfig
	S3       S3Config
	RabbitMQ RabbitMQConfig
	Trash    TrashConfig
	BookLink BookLinkConfig
	// ChangeLog belongs to the services that own shared data.
	ChangeLog ChangeLogConfig
}

type GlobalConfig struct {
	LogLevel   string
	ListenPort int
	// InternalListenPort, when set, serves a service's internal-only API
	// not meant to be reachable through the ingress.
	InternalListenPort int
}

type DatabaseConfig struct {
	Host     string
	Username string
	Password string
	Database string
	Port     int
	SSLMode  string
	Timezone string
}

type OauthConfig struct {
	// Issuer and Audience validate inbound tokens.
	Issuer   string
	Audience string
	// ClientID/ClientSecret authenticate this service's own outbound
	// requests via a client-credentials grant; not used for inbound
	// validation.
	ClientID     string
	ClientSecret string
}

type CorsConfig struct {
	AllowedOrigins   []string
	AllowCredentials bool
	AllowedHeaders   []string
	AllowedMethods   []string
}

type S3Config struct {
	AWSRegion       string
	AWSAccessKey    string
	AWSAccessSecret string
	BucketName      string
	Endpoint        string
	// ForcePathStyle addresses a bucket as <endpoint>/<bucket> instead of
	// <bucket>.<endpoint>, which needs a DNS record and certificate of its own.
	ForcePathStyle bool
}

type RabbitMQConfig struct {
	Username string
	Password string
	Host     string
}

type ApiClient struct {
	BaseURL string
}

type TrashConfig struct {
	RetentionDays  int
	PurgeInterval  time.Duration
	PurgeBatchSize int
}

// ChangeLogConfig says how long the log of changes to shared data is kept.
type ChangeLogConfig struct {
	// RetentionDays is 730, two years, when it is not set.
	RetentionDays int
}

// BookLinkConfig says where to find a book that is a recipe's source.
type BookLinkConfig struct {
	// URLTemplate is a shop's address with {isbn} where the ISBN goes.
	URLTemplate string
}

type LoggerInterface interface {
	Debugf(format string, args ...interface{})
	Infof(format string, args ...interface{})
	Warnf(format string, args ...interface{})
	Errorf(format string, args ...interface{})
}
