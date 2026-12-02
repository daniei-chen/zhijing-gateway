package service

import infraerrors "github.com/daniei-chen/zhijing-gateway/internal/pkg/errors"

var ErrPasskeyLoginRequired = infraerrors.Forbidden("PASSKEY_LOGIN_REQUIRED", "This account requires passkey sign-in")
