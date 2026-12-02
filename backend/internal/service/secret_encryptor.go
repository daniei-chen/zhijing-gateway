package service

// SecretEncryptor encrypts and decrypts credentials stored by the gateway.
type SecretEncryptor interface {
	Encrypt(plaintext string) (string, error)
	Decrypt(ciphertext string) (string, error)
}
