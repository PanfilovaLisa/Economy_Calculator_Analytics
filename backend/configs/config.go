package configs

import (
	"os"
	"runtime"
	"strconv"

	"github.com/joho/godotenv"
)

type Config struct {
	Db     DbConfig
	Server ServerConfig
	Curve  CurveConfig
	Data   DataConfig
	Output OutputConfig
}

type DbConfig struct {
	Dsn string
}

type ServerConfig struct {
	Addr           string
	MaxUploadBytes int64
	Workers        int
}

type CurveConfig struct {
	ServiceURL string
}

type DataConfig struct {
	IndicesDir string
}

type OutputConfig struct {
	Dir          string
	DecimalComma bool
}

func LoadConfig() *Config {
	if err := godotenv.Load(".env"); err != nil {
		_ = godotenv.Load("../.env")
	}

	workers := getenvInt("WORKERS", runtime.NumCPU())
	if workers < 1 {
		workers = 4
	}

	maxUploadMB := getenvInt("MAX_UPLOAD_MB", 1024)
	if maxUploadMB < 1 {
		maxUploadMB = 1024
	}

	return &Config{
		Db: DbConfig{
			Dsn: os.Getenv("DSN"),
		},
		Server: ServerConfig{
			Addr:           getenv("HTTP_ADDR", ":8082"),
			MaxUploadBytes: int64(maxUploadMB) << 20,
			Workers:        workers,
		},
		Curve: CurveConfig{
			ServiceURL: os.Getenv("CURVE_SERVICE_URL"),
		},
		Data: DataConfig{
			IndicesDir: getenv("INDICES_DIR", "./data"),
		},
		Output: OutputConfig{
			Dir:          getenv("OUTPUT_DIR", "../output"),
			DecimalComma: true,
		},
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getenvInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
