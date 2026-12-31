package selfupdate

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
)

var ErrRelayPreflight = errors.New("relay configuration is not valid for restart")

// Only fixed category/message pairs cross the loopback API. Never publish raw
// errors: URLs, local paths, proxy credentials and cert details can be private.
func classifyReleaseFailure(err error) (string, string) {
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var hostname x509.HostnameError
	var cert *tls.CertificateVerificationError
	var network net.Error
	switch {
	case errors.Is(err, ErrUnpublished):
		return "unpublished", "尚无已发布的签名升级清单。"
	case errors.Is(err, ErrReleaseSignature):
		return "signature", "发布签名无法通过可信公钥校验；已停止更新。"
	case errors.Is(err, ErrReleaseMetadata):
		return "manifest", "更新清单无效或过期；等待维护者重新发布。"
	case errors.As(err, &cert), errors.As(err, &unknown), errors.As(err, &invalid), errors.As(err, &hostname):
		return "tls", "连接发布渠道时证书验证失败。请核对系统时间、信任证书及已有代理设置；不要关闭 TLS 校验。"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout", "连接发布渠道超时。请检查网络或已有代理设置后重试。"
	case errors.As(err, &network):
		return "network", "无法连接发布渠道。请检查网络或已有代理设置后重试。"
	default:
		return "release_unavailable", "无法核实官方发布；请稍后重试或检查网络设置。"
	}
}
