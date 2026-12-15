package llm

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	awsSigV4Algorithm = "AWS4-HMAC-SHA256"
	awsSigV4Term      = "aws4_request"
	awsAmzDateFormat  = "20060102T150405Z"
	awsDateFormat     = "20060102"
)

// awsV4Credentials 保存用于 AWS SigV4 签名的静态或 STS 临时凭证。
type awsV4Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// signAWSV4 使用纯标准库实现 AWS Signature Version 4 对 HTTP 请求进行签名。
// 调用方需提供请求体原始字节及签名时间戳 now，以便保证签名的确定性。
func signAWSV4(req *http.Request, body []byte, creds awsV4Credentials, region, service string, now time.Time) error {
	if req == nil || req.URL == nil {
		return fmt.Errorf("aws sigv4: request or URL is nil")
	}

	utcNow := now.UTC()
	amzDate := utcNow.Format(awsAmzDateFormat)
	dateStamp := utcNow.Format(awsDateFormat)
	payloadHash := sha256Hex(body)

	// 设置必要的 SigV4 请求头
	if req.Host == "" {
		req.Host = req.URL.Host
	}
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if creds.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", creds.SessionToken)
	}

	canonicalURI := buildCanonicalURI(req.URL)
	canonicalQuery := buildCanonicalQuery(req.URL)
	canonicalHeaders, signedHeaders := buildCanonicalHeaders(req)

	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	credentialScope := strings.Join([]string{dateStamp, region, service, awsSigV4Term}, "/")
	stringToSign := strings.Join([]string{
		awsSigV4Algorithm,
		amzDate,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	signingKey := deriveSigV4SigningKey(creds.SecretAccessKey, dateStamp, region, service)
	signature := hex.EncodeToString(hmacSHA256(signingKey, []byte(stringToSign)))

	authHeader := fmt.Sprintf("%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		awsSigV4Algorithm, creds.AccessKeyID, credentialScope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)
	return nil
}

// deriveSigV4SigningKey 依次对日期、区域、服务和终止符做 HMAC-SHA256 派生签名密钥。
func deriveSigV4SigningKey(secretKey, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secretKey), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(region))
	kService := hmacSHA256(kRegion, []byte(service))
	return hmacSHA256(kService, []byte(awsSigV4Term))
}

// buildCanonicalURI 按非 S3 AWS 服务规范构造 CanonicalURI（对已转义路径再做 RFC3986 编码）。
func buildCanonicalURI(u *url.URL) string {
	escaped := u.EscapedPath()
	if escaped == "" {
		return "/"
	}
	// 非 S3 服务要求对路径段进行双重编码，保留斜杠分隔符
	return awsURIEscape(escaped, false)
}

// buildCanonicalQuery 按 AWS SigV4 规范对查询参数按名/值排序并编码。
func buildCanonicalQuery(u *url.URL) string {
	if u.RawQuery == "" {
		return ""
	}
	query := u.Query()
	type kv struct {
		k string
		v string
	}
	var pairs []kv
	for k, vals := range query {
		ek := awsURIEscape(k, true)
		if len(vals) == 0 {
			pairs = append(pairs, kv{k: ek, v: ""})
			continue
		}
		for _, v := range vals {
			pairs = append(pairs, kv{k: ek, v: awsURIEscape(v, true)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].k == pairs[j].k {
			return pairs[i].v < pairs[j].v
		}
		return pairs[i].k < pairs[j].k
	})
	parts := make([]string, len(pairs))
	for i, p := range pairs {
		parts[i] = p.k + "=" + p.v
	}
	return strings.Join(parts, "&")
}

// buildCanonicalHeaders 收集并规范化请求头，返回 CanonicalHeaders 与 SignedHeaders 列表。
func buildCanonicalHeaders(req *http.Request) (string, string) {
	headerMap := make(map[string]string, len(req.Header)+1)
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	headerMap["host"] = normalizeHeaderValue(host)

	for k, vals := range req.Header {
		lk := strings.ToLower(k)
		// Authorization / User-Agent 不参与签名，避免代理改写导致验签失败
		if lk == "authorization" || lk == "user-agent" {
			continue
		}
		normVals := make([]string, len(vals))
		for i, v := range vals {
			normVals[i] = normalizeHeaderValue(v)
		}
		headerMap[lk] = strings.Join(normVals, ",")
	}

	keys := make([]string, 0, len(headerMap))
	for k := range headerMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var canonBuf strings.Builder
	for _, k := range keys {
		canonBuf.WriteString(k)
		canonBuf.WriteByte(':')
		canonBuf.WriteString(headerMap[k])
		canonBuf.WriteByte('\n')
	}
	return canonBuf.String(), strings.Join(keys, ";")
}

// normalizeHeaderValue 去除首尾空白并将连续空白折叠为单个空格。
func normalizeHeaderValue(v string) string {
	fields := strings.Fields(strings.TrimSpace(v))
	return strings.Join(fields, " ")
}

// awsURIEscape 按 RFC3986 执行 AWS 风格百分号编码；encodeSlash 为 false 时保留 '/'。
func awsURIEscape(s string, encodeSlash bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else if c == '/' && !encodeSlash {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(data)
	return mac.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
