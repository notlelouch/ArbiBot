// internal/config/config.go
package config

import (
	"os"
	"strings"
)

type ExchangeConfig struct {
	APIKey     string
	APISecret  string
	Passphrase string
	Testnet    bool
}

type Config struct {
	KuCoin            ExchangeConfig
	Bybit             ExchangeConfig
	BingX             ExchangeConfig
	Hyperliquid       ExchangeConfig
	EnableLiveTrading bool // must be explicitly set to true via LIVE_TRADING=true
}

// LoadConfig loads configuration from environment variables
func LoadConfig() *Config {
	return &Config{
		KuCoin: ExchangeConfig{
			APIKey:     getEnv("KUCOIN_API_KEY", ""),
			APISecret:  getEnv("KUCOIN_API_SECRET", ""),
			Passphrase: getEnv("KUCOIN_PASSPHRASE", ""),
			Testnet:    getEnvBool("KUCOIN_TESTNET", false),
		},
		Bybit: ExchangeConfig{
			APIKey:    getEnv("BYBIT_API_KEY", ""),
			APISecret: getEnv("BYBIT_API_SECRET", ""),
			Testnet:   getEnvBool("BYBIT_TESTNET", false),
		},
		BingX: ExchangeConfig{
			APIKey:    getEnv("BINGX_API_KEY", ""),
			APISecret: getEnv("BINGX_API_SECRET", ""),
			Testnet:   getEnvBool("BINGX_TESTNET", false),
		},
		Hyperliquid: ExchangeConfig{
			APIKey:    getEnv("HYPERLIQUID_API_KEY", ""),
			APISecret: getEnv("HYPERLIQUID_API_SECRET", ""),
			Testnet:   getEnvBool("HYPERLIQUID_TESTNET", true),
		},
		EnableLiveTrading: getEnvBool("LIVE_TRADING", false),
	}
}

func getEnv(key, defaultVal string) string {
	if value, exists := os.LookupEnv(key); exists {
		return strings.TrimSpace(value)
	}
	return defaultVal
}

func getEnvBool(key string, defaultVal bool) bool {
	val := getEnv(key, "")
	if val == "" {
		return defaultVal
	}
	return strings.ToLower(val) == "true" || strings.ToLower(val) == "1"
}

// HasKuCoinCredentials checks if KuCoin credentials are configured
func (c *Config) HasKuCoinCredentials() bool {
	return c.KuCoin.APIKey != "" && c.KuCoin.APISecret != "" && c.KuCoin.Passphrase != ""
}

// HasBybitCredentials checks if Bybit credentials are configured
func (c *Config) HasBybitCredentials() bool {
	return c.Bybit.APIKey != "" && c.Bybit.APISecret != ""
}

// HasBingXCredentials checks if BingX credentials are configured
func (c *Config) HasBingXCredentials() bool {
	return c.BingX.APIKey != "" && c.BingX.APISecret != ""
}

// HasHyperliquidCredentials checks if Hyperliquid credentials are configured
func (c *Config) HasHyperliquidCredentials() bool {
	return c.Hyperliquid.APIKey != "" && c.Hyperliquid.APISecret != ""
}
