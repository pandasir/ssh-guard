// Package sshcert validates OpenSSH user certificates attached to shared keys.
package sshcert

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"time"

	"golang.org/x/crypto/ssh"
)

func Parse(text string) (*ssh.Certificate, string, error) {
	if len(text) > 1<<20 {
		return nil, "", errors.New("证书过大")
	}
	key, comment, _, rest, err := ssh.ParseAuthorizedKey([]byte(text))
	if err != nil || len(bytes.TrimSpace(rest)) != 0 {
		return nil, "", errors.New("无效的 OpenSSH 用户证书")
	}
	cert, ok := key.(*ssh.Certificate)
	if !ok || cert.CertType != ssh.UserCert {
		return nil, "", errors.New("需要 OpenSSH 用户证书")
	}
	normalized := string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(cert)))
	if comment != "" {
		normalized += " " + comment
	}
	return cert, normalized, nil
}

func Pair(cert *ssh.Certificate, signer ssh.Signer) (ssh.Signer, error) {
	paired, err := ssh.NewCertSigner(cert, signer)
	if err != nil {
		return nil, fmt.Errorf("证书与私钥不匹配：%w", err)
	}
	return paired, nil
}

func ValidateTime(cert *ssh.Certificate, now time.Time) error {
	unix := now.Unix()
	if unix < 0 || uint64(unix) < cert.ValidAfter {
		return errors.New("证书尚未生效")
	}
	if cert.ValidBefore != ssh.CertTimeInfinity && (cert.ValidBefore > math.MaxInt64 || uint64(unix) >= cert.ValidBefore) {
		return errors.New("证书已过期")
	}
	return nil
}

func Status(cert *ssh.Certificate, now time.Time) string {
	status := "有效"
	if err := ValidateTime(cert, now); err != nil {
		status = err.Error()
	}
	if cert.ValidBefore == ssh.CertTimeInfinity {
		return status + "，有效期无限"
	}
	end := time.Unix(int64(cert.ValidBefore), 0).Local()
	return fmt.Sprintf("%s，到期 %s（剩余 %s）", status, end.Format("2006-01-02 15:04:05 MST"), end.Sub(now).Round(time.Second))
}
