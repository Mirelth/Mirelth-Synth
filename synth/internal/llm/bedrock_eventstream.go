package llm

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
)

const (
	// AWS EventStream 帧最小长度为 16 字节（12 字节前导 + 4 字节尾部的消息 CRC）
	eventStreamMinLen = 16
	// 单帧最大限制 16MB，防止异常长度导致内存溢出
	eventStreamMaxLen = 16 * 1024 * 1024
)

// bedrockEventFrame 表示解码后的单条 AWS EventStream 二进制帧。
type bedrockEventFrame struct {
	Headers map[string]string
	Payload []byte
}

// readBedrockEventFrame 从流中读取并校验一帧 AWS EventStream 消息。
// 遇到流正常结束时返回 io.EOF。
func readBedrockEventFrame(r io.Reader) (*bedrockEventFrame, error) {
	var prelude [12]byte
	if _, err := io.ReadFull(r, prelude[:]); err != nil {
		return nil, err
	}

	totalLen := binary.BigEndian.Uint32(prelude[0:4])
	headersLen := binary.BigEndian.Uint32(prelude[4:8])
	preludeCRC := binary.BigEndian.Uint32(prelude[8:12])

	if crc32.ChecksumIEEE(prelude[0:8]) != preludeCRC {
		return nil, fmt.Errorf("bedrock eventstream: prelude CRC mismatch")
	}
	if totalLen < eventStreamMinLen || totalLen > eventStreamMaxLen {
		return nil, fmt.Errorf("bedrock eventstream: invalid total length %d", totalLen)
	}
	if uint64(headersLen)+eventStreamMinLen > uint64(totalLen) {
		return nil, fmt.Errorf("bedrock eventstream: invalid headers length %d (total %d)", headersLen, totalLen)
	}

	restLen := totalLen - 12
	rest := make([]byte, restLen)
	if _, err := io.ReadFull(r, rest); err != nil {
		return nil, fmt.Errorf("bedrock eventstream: read frame body: %w", err)
	}

	// 校验整帧消息 CRC（prelude 12 字节 + headers + payload）
	msgCRC := binary.BigEndian.Uint32(rest[len(rest)-4:])
	crc := crc32.NewIEEE()
	_, _ = crc.Write(prelude[:])
	_, _ = crc.Write(rest[:len(rest)-4])
	if crc.Sum32() != msgCRC {
		return nil, fmt.Errorf("bedrock eventstream: message CRC mismatch")
	}

	headersData := rest[:headersLen]
	payloadData := rest[headersLen : len(rest)-4]

	headers, err := parseEventStreamHeaders(headersData)
	if err != nil {
		return nil, err
	}

	return &bedrockEventFrame{
		Headers: headers,
		Payload: payloadData,
	}, nil
}

// parseEventStreamHeaders 解析 EventStream 二进制头部键值对（提取字符串与字节类型头）。
func parseEventStreamHeaders(data []byte) (map[string]string, error) {
	headers := make(map[string]string)
	pos := 0
	for pos < len(data) {
		nameLen := int(data[pos])
		pos++
		if pos+nameLen+1 > len(data) {
			return nil, fmt.Errorf("bedrock eventstream: truncated header name")
		}
		name := string(data[pos : pos+nameLen])
		pos += nameLen

		valType := data[pos]
		pos++

		switch valType {
		case 0, 1: // bool true / false (0 字节)
		case 2: // byte (1 字节)
			pos++
		case 3: // short (2 字节)
			pos += 2
		case 4: // int (4 字节)
			pos += 4
		case 5, 8: // long / timestamp (8 字节)
			pos += 8
		case 9: // uuid (16 字节)
			pos += 16
		case 6, 7: // bytes / string (2 字节长度 + 内容)
			if pos+2 > len(data) {
				return nil, fmt.Errorf("bedrock eventstream: truncated string header length")
			}
			valLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
			pos += 2
			if pos+valLen > len(data) {
				return nil, fmt.Errorf("bedrock eventstream: truncated string header value")
			}
			headers[name] = string(data[pos : pos+valLen])
			pos += valLen
		default:
			return nil, fmt.Errorf("bedrock eventstream: unsupported header type %d", valType)
		}
		if pos > len(data) {
			return nil, fmt.Errorf("bedrock eventstream: header overflow")
		}
	}
	return headers, nil
}

// encodeBedrockEventFrame 编码单条 AWS EventStream 二进制帧（供单元测试构造模拟流）。
func encodeBedrockEventFrame(messageType, eventType, payloadJSON string) []byte {
	var headersBuf bytes.Buffer
	writeStrHeader := func(k, v string) {
		headersBuf.WriteByte(byte(len(k)))
		headersBuf.WriteString(k)
		headersBuf.WriteByte(7) // string 类型
		_ = binary.Write(&headersBuf, binary.BigEndian, uint16(len(v)))
		headersBuf.WriteString(v)
	}

	if messageType != "" {
		writeStrHeader(":message-type", messageType)
	}
	if eventType != "" {
		if messageType == "exception" {
			writeStrHeader(":exception-type", eventType)
		} else {
			writeStrHeader(":event-type", eventType)
		}
	}
	writeStrHeader(":content-type", "application/json")

	headersBytes := headersBuf.Bytes()
	payloadBytes := []byte(payloadJSON)
	totalLen := uint32(12 + len(headersBytes) + len(payloadBytes) + 4)

	var frame bytes.Buffer
	_ = binary.Write(&frame, binary.BigEndian, totalLen)
	_ = binary.Write(&frame, binary.BigEndian, uint32(len(headersBytes)))
	preludeCRC := crc32.ChecksumIEEE(frame.Bytes())
	_ = binary.Write(&frame, binary.BigEndian, preludeCRC)
	frame.Write(headersBytes)
	frame.Write(payloadBytes)
	msgCRC := crc32.ChecksumIEEE(frame.Bytes())
	_ = binary.Write(&frame, binary.BigEndian, msgCRC)

	return frame.Bytes()
}
