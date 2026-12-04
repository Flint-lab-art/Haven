package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

func FernetEncrypt(key, value string) (string, error) {
	decodedKey, err := base64.URLEncoding.DecodeString(key)
	if err != nil || len(decodedKey) != 32 {
		return "", errors.New("invalid TOTP encryption key")
	}
	block, err := aes.NewCipher(decodedKey[16:])
	if err != nil {
		return "", err
	}
	padding := aes.BlockSize - len(value)%aes.BlockSize
	plain := make([]byte, len(value)+padding)
	copy(plain, value)
	for index := len(value); index < len(plain); index++ {
		plain[index] = byte(padding)
	}
	token := make([]byte, 1+8+aes.BlockSize+len(plain))
	token[0] = 0x80
	binary.BigEndian.PutUint64(token[1:9], uint64(time.Now().Unix()))
	if _, err := rand.Read(token[9 : 9+aes.BlockSize]); err != nil {
		return "", err
	}
	cipher.NewCBCEncrypter(block, token[9:9+aes.BlockSize]).CryptBlocks(token[25:], plain)
	signature := hmac.New(sha256.New, decodedKey[:16])
	signature.Write(token)
	token = append(token, signature.Sum(nil)...)
	return base64.URLEncoding.EncodeToString(token), nil
}

func FernetDecrypt(key, value string) (string, error) {
	decodedKey, err := base64.URLEncoding.DecodeString(key)
	if err != nil || len(decodedKey) != 32 {
		return "", errors.New("invalid TOTP encryption key")
	}
	token, err := base64.URLEncoding.DecodeString(value)
	if err != nil || len(token) < 1+8+aes.BlockSize+aes.BlockSize+sha256.Size || (len(token)-1-8-aes.BlockSize-sha256.Size)%aes.BlockSize != 0 {
		return "", errors.New("invalid encrypted TOTP secret")
	}
	messageEnd := len(token) - sha256.Size
	signature := hmac.New(sha256.New, decodedKey[:16])
	signature.Write(token[:messageEnd])
	if subtle.ConstantTimeCompare(signature.Sum(nil), token[messageEnd:]) != 1 || token[0] != 0x80 {
		return "", errors.New("encrypted TOTP secret does not match the configured key")
	}
	block, err := aes.NewCipher(decodedKey[16:])
	if err != nil {
		return "", err
	}
	plain := make([]byte, messageEnd-25)
	cipher.NewCBCDecrypter(block, token[9:25]).CryptBlocks(plain, token[25:messageEnd])
	if len(plain) == 0 {
		return "", errors.New("invalid encrypted TOTP secret")
	}
	padding := int(plain[len(plain)-1])
	if padding == 0 || padding > aes.BlockSize || padding > len(plain) {
		return "", errors.New("invalid encrypted TOTP secret")
	}
	for _, value := range plain[len(plain)-padding:] {
		if int(value) != padding {
			return "", fmt.Errorf("invalid encrypted TOTP padding")
		}
	}
	return string(plain[:len(plain)-padding]), nil
}
