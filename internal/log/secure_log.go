// Package log implements encrypted secure logging for Sovexis Node.
// Each log line is independently encrypted with AES-256-GCM.
// Encryption key derived from node pairing key via HKDF-SHA256.
// Retention: 30 days, 100MB per-file, 1GB total.
package log

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/hkdf"
)

// LogLevel 日志级别
type LogLevel int

const (
	LevelInfo  LogLevel = 0
	LevelWarn  LogLevel = 1
	LevelError LogLevel = 2
)

func (l LogLevel) String() string {
	switch l {
	case LevelInfo:
		return "INFO"
	case LevelWarn:
		return "WARN"
	case LevelError:
		return "ERROR"
	default:
		return "UNKNOWN"
	}
}

func parseLogLevel(s string) LogLevel {
	switch strings.ToUpper(s) {
	case "INFO":
		return LevelInfo
	case "WARN":
		return LevelWarn
	case "ERROR":
		return LevelError
	default:
		return LevelInfo
	}
}

const (
	maxLogFileSize    = 100 * 1024 * 1024 // 100MB per file
	maxTotalLogSize   = 1 * 1024 * 1024 * 1024 // 1GB total
	retentionDays     = 30
	logFileSuffix     = ".slog"
	hkdfInfo          = "sovexis-node-log"
)

// LogEntry 一条日志记录
type LogEntry struct {
	Timestamp time.Time `json:"timestamp"`
	Level     LogLevel  `json:"level"`
	Module    string    `json:"module"`
	Message   string    `json:"message"`
}

// LogQueryOptions 日志查询过滤条件
type LogQueryOptions struct {
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
	Level     LogLevel  `json:"level"`
	Module    string    `json:"module"`
	Limit     int       `json:"limit"`
}

// SecureLogger 加密日志器
type SecureLogger struct {
	mu            sync.RWMutex
	encryptionKey []byte
	baseDir       string
}

// NewSecureLogger 创建加密日志器
// pairingKey: 节点配对密钥
// baseDir: 日志存储目录
func NewSecureLogger(pairingKey []byte, baseDir string) (*SecureLogger, error) {
	logDir := filepath.Join(baseDir, "logs")
	if err := os.MkdirAll(logDir, 0700); err != nil {
		return nil, fmt.Errorf("创建日志目录失败: %w", err)
	}

	// HKDF-SHA256(pairingKey, "sovexis-node-log") → 32 字节密钥
	encryptionKey := deriveEncryptionKey(pairingKey)

	logger := &SecureLogger{
		encryptionKey: encryptionKey,
		baseDir:       logDir,
	}

	// 启动时删除过期日志
	if err := logger.cleanupOldLogs(); err != nil {
		return nil, fmt.Errorf("清理过期日志失败: %w", err)
	}

	return logger, nil
}

// deriveEncryptionKey 派生加密密钥
func deriveEncryptionKey(pairingKey []byte) []byte {
	hkdfReader := hkdf.New(sha256.New, pairingKey, nil, []byte(hkdfInfo))
	key := make([]byte, 32)
	if _, err := io.ReadFull(hkdfReader, key); err != nil {
		log.Printf("[SecureLog] HKDF key derivation failed: %v — logging disabled", err)
		return nil
	}
	return key
}

// Append 追加一行加密日志
func (l *SecureLogger) Append(level LogLevel, module string, message string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	// 检查是否需要轮转（100MB 单文件 / 1GB 总大小）
	if err := l.rotateIfNeeded(); err != nil {
		return fmt.Errorf("日志轮转检查失败: %w", err)
	}

	// 构建明 文日志行
	timestamp := time.Now().UTC()
	plainLine := fmt.Sprintf("[%s] [%s] [%s] %s\n",
		timestamp.Format(time.RFC3339), level.String(), module, message)

	// 加密日志行
	encrypted, err := l.encrypt([]byte(plainLine))
	if err != nil {
		return fmt.Errorf("加密日志失败: %w", err)
	}

	// 写入当日日志文件
	logFileName := timestamp.Format("2006-01-02") + logFileSuffix
	logPath := filepath.Join(l.baseDir, logFileName)

	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("打开日志文件失败: %w", err)
	}
	defer f.Close()

	if _, err := f.Write(encrypted); err != nil {
		return fmt.Errorf("写入日志失败: %w", err)
	}

	return nil
}

// Info 快捷方法
func (l *SecureLogger) Info(module string, message string) {
	_ = l.Append(LevelInfo, module, message)
}

// Warn 快捷方法
func (l *SecureLogger) Warn(module string, message string) {
	_ = l.Append(LevelWarn, module, message)
}

// Error 快捷方法
func (l *SecureLogger) Error(module string, message string) {
	_ = l.Append(LevelError, module, message)
}

// Query 查询日志
func (l *SecureLogger) Query(opts LogQueryOptions) ([]LogEntry, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	entries, err := l.listLogFiles()
	if err != nil {
		return nil, err
	}

	var results []LogEntry

	for _, entry := range entries {
		// 时间范围过滤
		if !opts.StartTime.IsZero() && entry.Timestamp.Before(opts.StartTime) {
			continue
		}
		if !opts.EndTime.IsZero() && entry.Timestamp.After(opts.EndTime) {
			continue
		}

		// 级别过滤
		if opts.Level > LevelInfo && entry.Level < opts.Level {
			continue
		}

		// 模块过滤
		if opts.Module != "" && entry.Module != opts.Module {
			continue
		}

		results = append(results, entry)

		// 数量限制
		if opts.Limit > 0 && len(results) >= opts.Limit {
			break
		}
	}

	// 按时间倒序
	sort.Slice(results, func(i, j int) bool {
		return results[i].Timestamp.After(results[j].Timestamp)
	})

	return results, nil
}

// Export 导出解密日志到文件
func (l *SecureLogger) Export(opts LogQueryOptions, outputPath string) error {
	entries, err := l.Query(opts)
	if err != nil {
		return err
	}

	f, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("创建导出文件失败: %w", err)
	}
	defer f.Close()

	for _, entry := range entries {
		line := fmt.Sprintf("[%s] [%s] [%s] %s\n",
			entry.Timestamp.Format(time.RFC3339),
			entry.Level.String(),
			entry.Module,
			entry.Message,
		)
		if _, err := f.WriteString(line); err != nil {
			return fmt.Errorf("写入导出文件失败: %w", err)
		}
	}

	return nil
}

// listLogFiles 列出并解密所有日志文件
func (l *SecureLogger) listLogFiles() ([]LogEntry, error) {
	dirEntries, err := os.ReadDir(l.baseDir)
	if err != nil {
		return nil, fmt.Errorf("读取日志目录失败: %w", err)
	}

	var allEntries []LogEntry

	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), logFileSuffix) {
			continue
		}

		logPath := filepath.Join(l.baseDir, de.Name())
		data, err := os.ReadFile(logPath)
		if err != nil {
			continue
		}

		// 逐块解密
		entries, err := l.decryptLines(data)
		if err != nil {
			continue
		}

		allEntries = append(allEntries, entries...)
	}

	return allEntries, nil
}

// cleanupOldLogs 删除过期日志
func (l *SecureLogger) cleanupOldLogs() error {
	dirEntries, err := os.ReadDir(l.baseDir)
	if err != nil {
		return err
	}

	cutoff := time.Now().AddDate(0, 0, -retentionDays)

	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), logFileSuffix) {
			continue
		}

		// 解析日期: YYYY-MM-DD.slog
		dateStr := strings.TrimSuffix(de.Name(), logFileSuffix)
		fileDate, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			continue
		}

		if fileDate.Before(cutoff) {
			logPath := filepath.Join(l.baseDir, de.Name())
			os.Remove(logPath)
		}
	}

	return nil
}

// rotateIfNeeded 检查是否需要轮转
func (l *SecureLogger) rotateIfNeeded() error {
	// 检查当日文件大小
	todayFile := time.Now().UTC().Format("2006-01-02") + logFileSuffix
	logPath := filepath.Join(l.baseDir, todayFile)

	if info, err := os.Stat(logPath); err == nil {
		if info.Size() > maxLogFileSize {
			// 重命名当日文件
			rotated := time.Now().UTC().Format("2006-01-02-150405") + logFileSuffix
			os.Rename(logPath, filepath.Join(l.baseDir, rotated))
		}
	}

	// 检查总大小
	var totalSize int64
	dirEntries, err := os.ReadDir(l.baseDir)
	if err != nil {
		return err
	}

	type fileInfo struct {
		path    string
		modTime time.Time
		size    int64
	}
	var files []fileInfo

	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), logFileSuffix) {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		totalSize += info.Size()
		files = append(files, fileInfo{
			path:    filepath.Join(l.baseDir, de.Name()),
			modTime: info.ModTime(),
			size:    info.Size(),
		})
	}

	// 超过 1GB 总大小，删除最旧文件
	if totalSize > maxTotalLogSize {
		sort.Slice(files, func(i, j int) bool {
			return files[i].modTime.Before(files[j].modTime)
		})
		for _, f := range files {
			// 在删除前记录文件大小，避免 os.Remove 后 os.Stat 失败
			fileSize := f.size
			os.Remove(f.path)
			totalSize -= fileSize
			if totalSize <= maxTotalLogSize {
				break
			}
		}
	}

	return nil
}

// ── AES-256-GCM 加 解密 ──

// 加密格式: [2 bytes ivLen] [iv] [4 bytes ciphertextLen] [ciphertext+tag]
func (l *SecureLogger) encrypt(plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(l.encryptionKey)
	if err != nil {
		return nil, err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	iv := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return nil, err
	}

	ciphertext := gcm.Seal(nil, iv, plaintext, nil)

	// 编码格式
	result := make([]byte, 2+len(iv)+4+len(ciphertext))
	offset := 0
	binary.BigEndian.PutUint16(result[offset:], uint16(len(iv)))
	offset += 2
	copy(result[offset:], iv)
	offset += len(iv)
	binary.BigEndian.PutUint32(result[offset:], uint32(len(ciphertext)))
	offset += 4
	copy(result[offset:], ciphertext)

	return result, nil
}

// decrypt 解密单条加密数据
func (l *SecureLogger) decrypt(data []byte) ([]byte, error) {
	if len(data) < 6 {
		return nil, fmt.Errorf("数据太短")
	}

	offset := 0
	ivLen := int(binary.BigEndian.Uint16(data[offset:]))
	offset += 2
	if offset+ivLen+4 > len(data) {
		return nil, fmt.Errorf("数据格式错误")
	}
	iv := data[offset : offset+ivLen]
	offset += ivLen

	ctLen := int(binary.BigEndian.Uint32(data[offset:]))
	offset += 4
	if offset+ctLen > len(data) {
		return nil, fmt.Errorf("数据格式错误")
	}
	ciphertext := data[offset : offset+ctLen]

	block, err := aes.NewCipher(l.encryptionKey)
	if err != nil {
		return nil, err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	return gcm.Open(nil, iv, ciphertext, nil)
}

// decryptLines 从文件数据中逐条目解密
func (l *SecureLogger) decryptLines(fileData []byte) ([]LogEntry, error) {
	var entries []LogEntry
	data := fileData

	for len(data) > 6 {
		// 读取一条加密条目
		if len(data) < 6 {
			break
		}
		offset := 0
		ivLen := int(binary.BigEndian.Uint16(data[offset:]))
		offset += 2
		if offset+ivLen+4 > len(data) {
			break
		}
		_ = ivLen // iv is used inside decrypt
		_ = offset
		offset2 := offset + ivLen
		if offset2+4 > len(data) {
			break
		}
		ctLen := int(binary.BigEndian.Uint32(data[offset2:]))
		offset2 += 4
		totalEntryLen := 2 + ivLen + 4 + ctLen
		if totalEntryLen > len(data) {
			break
		}

		entryData := data[:totalEntryLen]
		data = data[totalEntryLen:]

		plain, err := l.decrypt(entryData)
		if err != nil {
			continue
		}

		// 解析明文行: [timestamp] [LEVEL] [module] message
		entry, err := parseLogLine(string(plain))
		if err != nil {
			continue
		}
		entries = append(entries, entry)
	}

	return entries, nil
}

// parseLogLine 解析日志行
func parseLogLine(line string) (LogEntry, error) {
	line = strings.TrimSpace(line)
	// 格式: [2026-06-07T15:30:00Z] [INFO] [module] message
	parts := strings.SplitN(line, "]", 4)
	if len(parts) < 4 {
		return LogEntry{}, fmt.Errorf("无效日志格式")
	}

	tsStr := strings.TrimPrefix(strings.TrimSpace(parts[0]), "[")
	timestamp, err := time.Parse(time.RFC3339, tsStr)
	if err != nil {
		return LogEntry{}, fmt.Errorf("解析时间失败: %w", err)
	}

	levelStr := strings.TrimPrefix(strings.TrimSpace(parts[1]), "[")
	level := parseLogLevel(levelStr)

	module := strings.TrimPrefix(strings.TrimSpace(parts[2]), "[")
	message := strings.TrimPrefix(strings.TrimSpace(parts[3]), " ")

	return LogEntry{
		Timestamp: timestamp,
		Level:     level,
		Module:    module,
		Message:   message,
	}, nil
}
