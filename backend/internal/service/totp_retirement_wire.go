package service

import "github.com/daniei-chen/zhijing-gateway/internal/config"

func ProvideTotpService(users UserRepository, encryptor SecretEncryptor, cache TotpCache, settings *SettingService, email *EmailService, queue *EmailQueueService, passkeys *PasskeyService, cfg *config.Config) *TotpService {
	svc := NewTotpService(users, encryptor, cache, settings, email, queue)
	svc.ConfigurePasskeyStepUp(passkeys, cfg.WebAuthn.TotpRetirementEnabled)
	return svc
}
