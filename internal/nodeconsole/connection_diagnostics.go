package nodeconsole

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
)

// Never expose upstream transport errors (which can contain private paths,
// proxy details and credentials). Classify typed TLS errors only.
func connectionDiagnostic(err error) (code, message string, ok bool) {
	var invalid x509.CertificateInvalidError
	if errors.As(err, &invalid) && invalid.Reason == x509.Expired {
		return "center_certificate_time", "中心证书尚未生效或已过期，请核对系统时间并联系 Owner 维护证书。不会跳过验证或自动重新配对。", true
	}
	var verification *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	if errors.As(err, &verification) || errors.As(err, &unknown) || errors.As(err, &hostname) || errors.As(err, &invalid) {
		return "center_certificate_invalid", "中心或中继证书验证失败，请联系 Owner 核对原证书与地址。不会关闭 TLS 校验。", true
	}
	return "", "", false
}
