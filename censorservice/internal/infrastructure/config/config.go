package config

import (
	"fmt"
	"log"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

type GRPCConfig struct {
	Address string `yaml:"address"`
}

type CensorConfig struct {
	BannedWords []string `yaml:"banned_words"`
}

type Config struct {
	GRPC   GRPCConfig   `yaml:"grpc"`
	Censor CensorConfig `yaml:"censor"`
}

// LoadConfig загружает конфигурацию из YAML файла с поддержкой подстановки переменных окружения.
func LoadConfig(configPath string) (*Config, error) {
	if configPath == "" {
		log.Println("config path is empty")
		return nil, fmt.Errorf("config path is empty")
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		log.Println("failed to read config file")
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}
	expanded := os.ExpandEnv(string(raw))

	var cfg Config
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		log.Println("failed to parse config yaml")
		return nil, fmt.Errorf("failed to parse config yaml: %w", err)
	}
	return &cfg, nil
}

func (c *Config) GetGRPCAddr() string {
	if v := os.Getenv("GRPC_PORT"); v != "" {
		return v
	}
	if c.GRPC.Address != "" {
		return c.GRPC.Address
	}
	return ":50051"
}

func (c *Config) GetBannedWords() []string {
	// env override CENSOR_BANNED_WORDS=word1,word2
	if v := os.Getenv("CENSOR_BANNED_WORDS"); v != "" {
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if len(c.Censor.BannedWords) > 0 {
		return c.Censor.BannedWords
	}
	return []string{"спам", "мошен", "лохотрон", "обман", "scam", "spam"}
}


