package config

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

func LoadTestPaymentKey(value, environment string) ([]byte, error) {
	if value == "" {
		return nil, nil
	}
	key, err := hex.DecodeString(value)
	if environment != "test" || err != nil || len(key) != 32 {
		return nil, errors.New("test payments require APP_ENV=test and a 32-byte key")
	}
	return key, nil
}

func TestPaymentProof(key []byte) []byte {
	proof := hmac.New(sha256.New, key)
	proof.Write([]byte("aba:agent-billing:simulator:v1"))
	return proof.Sum(nil)
}
