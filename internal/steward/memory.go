// Package steward - 管家AI 向量数据库长期记忆系统
//
// 设计原则:
//   1. 主权优先 - 所有记忆存储在本地 PebbleDB, 加密保护
//   2. 渐进检索 - 时间轴→场景标签→向量相似度(HNSW O(log N))→压缩
//   3. 模型可替换 - 嵌入模型与向量库解耦
//   4. 质量优先 - 预设分类筛选 + 管家自动学习
//   5. 嵌入模型强制依赖 - 无模型不启动，不降级
//
// 存储: PebbleDB + HNSW 内存索引 (VectorStore)
package steward

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
)

// MemoryFragment 记忆片段
type MemoryFragment struct {
	MemoryID       string    `json:"memory_id"`
	Timestamp      int64     `json:"timestamp"`
	SceneType      string    `json:"scene_type"`
	QualityLabel   string    `json:"quality_label"` // important / normal / corrected
	EmbeddingModel string    `json:"embedding_model"`
	Vector         []float32 `json:"vector"`
	Summary        string    `json:"summary"`
	UserFeedback   string    `json:"user_feedback"` // accepted / corrected / deleted
	RawTextPath    string    `json:"raw_text_path"`
	TopicKeywords  []string  `json:"topic_keywords,omitempty"`
}

// MemoryConfig 记忆配置
type MemoryConfig struct {
	StorageQuotaGB    int             `json:"storage_quota_gb"`
	RetrievalRange    string          `json:"retrieval_range"` // 7d/30d/90d/all
	RetrievalDepth    int             `json:"retrieval_depth"` // 默认5
	WeightShortTerm   int             `json:"weight_short_term"`
	WeightImportant   int             `json:"weight_important"`
	WeightHistory     int             `json:"weight_history"`
	EnabledCategories map[string]bool `json:"enabled_categories"`
	AutoAskEnabled    bool            `json:"auto_ask_enabled"`
	CurrentModel      string          `json:"current_model"`
	InferenceBackend  string          `json:"inference_backend"`
	mu                sync.RWMutex
}

// MemoryStore 向量记忆存储
// VectorStore (HNSW + PebbleDB) 提供 O(log N) 检索 + 并发安全
type MemoryStore struct {
	dataDir  string
	store    *VectorStore // PebbleDB + HNSW
	db       *pebble.DB
	config   *MemoryConfig
	mu       sync.RWMutex

	// 时间轴索引 (month -> memoryIDs, 用于L1过滤)
	timeIndex  map[string][]string
	sceneIndex map[string][]string

	// 嵌入模型管理器
	embedManager *EmbeddingManager

	// 自我调整状态
	selfAdjusting bool
	adjustStart   time.Time
}

// ErrEmbeddingUnavailable 嵌入模型不可用
var ErrEmbeddingUnavailable = fmt.Errorf("嵌入模型未加载，记忆功能暂不可用。请在记忆设置中加载嵌入模型")

// NewMemoryStore 创建记忆存储
// db: PebbleDB 实例 (由 steward.Manager 提供)
func NewMemoryStore(dataDir string, db *pebble.DB) (*MemoryStore, error) {
	if db == nil {
		return nil, fmt.Errorf("PebbleDB 未初始化，记忆系统无法启动")
	}

	memDir := filepath.Join(dataDir, "memory")
	dirs := []string{
		filepath.Join(memDir, "raw_texts"),
		filepath.Join(memDir, "summaries"),
		filepath.Join(memDir, "embedding_models"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0700); err != nil {
			return nil, fmt.Errorf("创建记忆目录失败: %w", err)
		}
	}

	store, err := OpenVectorStore(db)
	if err != nil {
		return nil, fmt.Errorf("向量存储打开失败: %w", err)
	}

	ms := &MemoryStore{
		dataDir:     memDir,
		store:       store,
		db:          db,
		timeIndex:   make(map[string][]string),
		sceneIndex:  make(map[string][]string),
		config:      DefaultMemoryConfig(),
	}
	ms.loadConfig()
	ms.rebuildTimeAndSceneIndices()

	// 初始化嵌入模型管理器
	em := NewEmbeddingManager(filepath.Join(memDir, "embedding_models"), ms.config)
	ms.embedManager = em

	// 检查嵌入模型可用性
	if err := em.CheckAvailability(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrEmbeddingUnavailable, err)
	}

	return ms, nil
}

// DefaultMemoryConfig 默认记忆配置
func DefaultMemoryConfig() *MemoryConfig {
	return &MemoryConfig{
		StorageQuotaGB:  100,
		RetrievalRange:  "30d",
		RetrievalDepth:  5,
		WeightShortTerm: 5,
		WeightImportant: 3,
		WeightHistory:   2,
		EnabledCategories: map[string]bool{
			"technical": true, "sovexis": true, "learning": true, "emotional": true,
			"daily_casual": false, "daily_media": false,
		},
		AutoAskEnabled:  true,
		CurrentModel:    "bge-small-zh",
		InferenceBackend: "cpu",
	}
}

// loadConfig 从 PebbleDB 加载记忆配置
func (ms *MemoryStore) loadConfig() {
	val, closer, err := ms.db.Get([]byte("mem_cfg"))
	if err != nil {
		return
	}
	defer closer.Close()
	var cfg MemoryConfig
	if json.Unmarshal(val, &cfg) == nil {
		cfg.mu = sync.RWMutex{}
		ms.config = &cfg
	}
}

// SaveConfig 保存记忆配置到 PebbleDB
func (ms *MemoryStore) SaveConfig() error {
	data, err := json.Marshal(ms.config)
	if err != nil {
		return err
	}
	return ms.db.Set([]byte("mem_cfg"), data, pebble.Sync)
}

// rebuildTimeAndSceneIndices 从 VectorStore 重建分层索引
func (ms *MemoryStore) rebuildTimeAndSceneIndices() {
	ms.timeIndex = make(map[string][]string)
	ms.sceneIndex = make(map[string][]string)

	frags := ms.store.List("", "", time.Time{}, 0)
	for _, frag := range frags {
		monthKey := time.Unix(frag.Timestamp, 0).Format("2006-01")
		ms.timeIndex[monthKey] = append(ms.timeIndex[monthKey], frag.MemoryID)
		ms.sceneIndex[frag.SceneType] = append(ms.sceneIndex[frag.SceneType], frag.MemoryID)
	}
}

// addToTimeIndex 将记忆ID加入时间轴索引
func (ms *MemoryStore) addToTimeIndex(frag *MemoryFragment) {
	monthKey := time.Unix(frag.Timestamp, 0).Format("2006-01")
	ms.timeIndex[monthKey] = append(ms.timeIndex[monthKey], frag.MemoryID)
	ms.sceneIndex[frag.SceneType] = append(ms.sceneIndex[frag.SceneType], frag.MemoryID)
}

// ── 记忆 CRUD ──

// StoreMemory 存储一条记忆 (推理后调用)
// 嵌入模型不可用时直接返回错误
func (ms *MemoryStore) StoreMemory(
	conversationText string,
	sceneType string,
	userFeedback string,
	rawTextPath string,
) (string, error) {
	ms.mu.Lock()
	defer ms.mu.Unlock()

	if !ms.config.isCategoryEnabled(sceneType) {
		return "", fmt.Errorf("分类 %s 未启用记忆存储", sceneType)
	}

	// 生成向量 (强制依赖嵌入模型)
	vector, err := ms.embedManager.GenerateEmbedding(conversationText)
	if err != nil {
		return "", fmt.Errorf("嵌入模型不可用，记忆存储失败: %w", err)
	}

	summary := conversationText
	if len([]rune(summary)) > 200 {
		summary = string([]rune(summary)[:200]) + "..."
	}

	qualityLabel := "normal"
	if userFeedback == "accepted" {
		qualityLabel = "important"
	} else if userFeedback == "corrected" {
		qualityLabel = "corrected"
	}

	frag := &MemoryFragment{
		MemoryID:       fmt.Sprintf("mem_%d_%s", time.Now().UnixNano(), randomHex(8)),
		Timestamp:      time.Now().Unix(),
		SceneType:      sceneType,
		QualityLabel:   qualityLabel,
		EmbeddingModel: ms.config.CurrentModel,
		Vector:         vector,
		Summary:        summary,
		UserFeedback:   userFeedback,
		RawTextPath:    rawTextPath,
	}

	if err := ms.store.Put(frag); err != nil {
		return "", fmt.Errorf("持久化记忆失败: %w", err)
	}

	ms.addToTimeIndex(frag)
	return frag.MemoryID, nil
}

// RetrieveMemories 分层检索记忆
// L1: 时间轴过滤 → L2: 场景标签匹配(+0.5加成) → L3: HNSW 向量检索 → L4: 90天+压缩摘要
func (ms *MemoryStore) RetrieveMemories(
	query string,
	currentScene string,
	limit int,
) []MemoryFragment {
	ms.mu.RLock()
	defer ms.mu.RUnlock()

	if limit <= 0 {
		limit = ms.config.RetrievalDepth
	}

	since := ms.sinceForRange()

	// 生成查询向量
	queryVec, err := ms.embedManager.GenerateEmbedding(query)
	if err != nil {
		// 嵌入模型不可用: 返回空 (已无降级)
		return nil
	}

	// HNSW 检索 + 时间过滤 + 场景筛选
	results := ms.store.Search(queryVec, currentScene, since, limit, true)

	out := make([]MemoryFragment, 0, limit)
	cutoff90d := time.Now().AddDate(0, 0, -90).Unix()

	for _, frag := range results {
		if len(out) >= limit {
			break
		}
		f := *frag
		if f.Timestamp < cutoff90d {
			f.Summary = "[压缩记忆] " + f.Summary
		}
		out = append(out, f)
	}
	return out
}

// ListMemories 列出记忆 (支持过滤)
func (ms *MemoryStore) ListMemories(
	sceneType string,
	qualityLabel string,
	timeRange string,
	limit int,
) []MemoryFragment {
	ms.mu.RLock()
	defer ms.mu.RUnlock()

	since := ms.sinceForString(timeRange)
	frags := ms.store.List(sceneType, qualityLabel, since, limit)
	out := make([]MemoryFragment, len(frags))
	for i, f := range frags {
		out[i] = *f
	}
	return out
}

// DeleteMemory 删除单条记忆
func (ms *MemoryStore) DeleteMemory(memoryID string) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()

	frag, err := ms.store.Get(memoryID)
	if err != nil {
		return err
	}
	if frag.RawTextPath != "" {
		os.Remove(frag.RawTextPath)
	}

	if err := ms.store.Delete(memoryID); err != nil {
		return err
	}

	// 重建索引 (简单策略，后续优化为精确删除)
	ms.rebuildTimeAndSceneIndices()
	return nil
}

// DeleteMemoriesBefore 批量删除
func (ms *MemoryStore) DeleteMemoriesBefore(beforeTimestamp int64) (int, error) {
	ms.mu.Lock()
	defer ms.mu.Unlock()

	count := 0
	since := time.Unix(beforeTimestamp, 0)
	frags := ms.store.List("", "", time.Time{}, 0)
	for _, frag := range frags {
		if frag.Timestamp < since.Unix() {
			if frag.RawTextPath != "" {
				os.Remove(frag.RawTextPath)
			}
			ms.store.Delete(frag.MemoryID)
			count++
		}
	}
	ms.rebuildTimeAndSceneIndices()
	return count, nil
}

// MarkImportant 标记记忆为重要/取消
func (ms *MemoryStore) MarkImportant(memoryID string, important bool) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()

	frag, err := ms.store.Get(memoryID)
	if err != nil {
		return err
	}
	if important {
		frag.QualityLabel = "important"
	} else {
		frag.QualityLabel = "normal"
	}
	return ms.store.Put(frag)
}

// CompressOldMemories 压缩90天前的旧记忆
func (ms *MemoryStore) CompressOldMemories() (int, error) {
	ms.mu.Lock()
	defer ms.mu.Unlock()

	cutoff90d := time.Now().AddDate(0, 0, -90).Unix()
	frags := ms.store.List("", "", time.Time{}, 0)

	sceneGroups := make(map[string][]*MemoryFragment)
	for _, frag := range frags {
		if frag.Timestamp < cutoff90d && !strings.HasPrefix(frag.Summary, "[压缩记忆]") {
			sceneGroups[frag.SceneType] = append(sceneGroups[frag.SceneType], frag)
		}
	}

	compressed := 0
	for scene, group := range sceneGroups {
		if len(group) <= 1 {
			continue
		}
		var summaries []string
		for _, frag := range group {
			summaries = append(summaries, frag.Summary)
			if frag.RawTextPath != "" {
				os.Remove(frag.RawTextPath)
			}
		}
		compressed++
		group[0].Summary = fmt.Sprintf("[压缩记忆] %s: %s",
			sceneLabels[scene], strings.Join(summaries, " | "))
		group[0].RawTextPath = ""
		ms.store.Put(group[0])
	}

	return compressed, nil
}

// RebuildAllIndices 用当前嵌入模型重建所有向量索引
func (ms *MemoryStore) RebuildAllIndices() error {
	ms.mu.Lock()
	defer ms.mu.Unlock()

	ms.selfAdjusting = true
	ms.adjustStart = time.Now()
	defer func() { ms.selfAdjusting = false }()

	frags := ms.store.List("", "", time.Time{}, 0)
	for _, frag := range frags {
		rawText := frag.Summary
		if frag.RawTextPath != "" {
			if data, err := os.ReadFile(frag.RawTextPath); err == nil {
				rawText = string(data)
			}
		}

		vector, err := ms.embedManager.GenerateEmbedding(rawText)
		if err != nil {
			return fmt.Errorf("嵌入模型不可用，重建索引失败: %w", err)
		}
		frag.Vector = vector
		frag.EmbeddingModel = ms.config.CurrentModel
		if err := ms.store.Put(frag); err != nil {
			return err
		}
	}

	// 重建 HNSW
	ms.store.Prune()
	return nil
}

// IsSelfAdjusting 是否正在自我调整
func (ms *MemoryStore) IsSelfAdjusting() bool {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	return ms.selfAdjusting
}

// GetStats 获取记忆统计
func (ms *MemoryStore) GetStats() map[string]interface{} {
	ms.mu.RLock()
	defer ms.mu.RUnlock()

	sceneCount := make(map[string]int)
	qualityCount := make(map[string]int)
	frags := ms.store.List("", "", time.Time{}, 0)
	for _, frag := range frags {
		sceneCount[frag.SceneType]++
		qualityCount[frag.QualityLabel]++
	}

	return map[string]interface{}{
		"total_fragments":      len(frags),
		"hnsw_nodes":           ms.store.DebugDump()["graph_alive"],
		"current_model":        ms.config.CurrentModel,
		"self_adjusting":       ms.selfAdjusting,
		"retrieval_range":      ms.config.RetrievalRange,
		"scene_distribution":   sceneCount,
		"quality_distribution": qualityCount,
	}
}

// ── 内部时间范围 ──

func (ms *MemoryStore) sinceForRange() time.Time {
	switch ms.config.RetrievalRange {
	case "7d":
		return time.Now().AddDate(0, 0, -7)
	case "30d":
		return time.Now().AddDate(0, 0, -30)
	case "90d":
		return time.Now().AddDate(0, 0, -90)
	default:
		return time.Time{}
	}
}

func (ms *MemoryStore) sinceForString(timeRange string) time.Time {
	switch timeRange {
	case "7d":
		return time.Now().AddDate(0, 0, -7)
	case "30d":
		return time.Now().AddDate(0, 0, -30)
	case "90d":
		return time.Now().AddDate(0, 0, -90)
	case "all", "":
		return time.Time{}
	default:
		return time.Time{}
	}
}

func (cfg *MemoryConfig) isCategoryEnabled(sceneType string) bool {
	cfg.mu.RLock()
	defer cfg.mu.RUnlock()
	if enabled, ok := cfg.EnabledCategories[sceneType]; ok {
		return enabled
	}
	return true
}

func randomHex(n int) string {
	b := make([]byte, n/2)
	for i := range b {
		b[i] = byte(time.Now().UnixNano()>>uint(i*4)) | 0x30
	}
	return fmt.Sprintf("%x", b)
}

// ── 桥接方法 ──

// GetConfig 获取记忆配置
func (ms *MemoryStore) GetConfig() *MemoryConfig {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	return ms.config
}

// UpdateConfig 更新记忆配置 (接收配置字段值)
func (ms *MemoryStore) UpdateConfig(storageQuota int, retrievalRange string, retrievalDepth int,
	wShort, wImp, wHist int, enabledCats map[string]bool, inferenceBackend string) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if storageQuota > 0 {
		ms.config.StorageQuotaGB = storageQuota
	}
	if retrievalRange != "" {
		ms.config.RetrievalRange = retrievalRange
	}
	if retrievalDepth > 0 {
		ms.config.RetrievalDepth = retrievalDepth
	}
	if wShort > 0 {
		ms.config.WeightShortTerm = wShort
	}
	if wImp > 0 {
		ms.config.WeightImportant = wImp
	}
	if wHist > 0 {
		ms.config.WeightHistory = wHist
	}
	if enabledCats != nil {
		ms.config.EnabledCategories = enabledCats
	}
	if inferenceBackend != "" {
		ms.config.InferenceBackend = inferenceBackend
	}
	return ms.SaveConfig()
}

// ListEmbeddingModels 列出可用嵌入模型
func (ms *MemoryStore) ListEmbeddingModels() []ModelInfo {
	return ms.embedManager.ListAvailableModels()
}

// SwitchEmbeddingModel 切换嵌入模型
func (ms *MemoryStore) SwitchEmbeddingModel(modelName string) error {
	return ms.embedManager.SwitchModel(modelName)
}

// ExportPackage 导出伙伴数据包
func (ms *MemoryStore) ExportPackage(
	outputPath string,
	stewardDid string,
	nodeDid string,
	masterPrivKey []byte,
) (string, error) {
	if ms.db == nil {
		return "", fmt.Errorf("PebbleDB 未初始化")
	}
	return ExportPackage(ms.db, ms.dataDir, stewardDid, nodeDid, masterPrivKey, outputPath)
}

// ImportPackage 导入伙伴数据包
func (ms *MemoryStore) ImportPackage(
	filePath string,
	masterPrivKey []byte,
	expectedStewardDid string,
) error {
	return ImportPackage(ms.db, ms.store, ms.dataDir, filePath, masterPrivKey, expectedStewardDid)
}

// MemoryCount returns the total number of stored memories.
func (ms *MemoryStore) MemoryCount() int {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	frags := ms.store.List("", "", time.Time{}, 0)
	return len(frags)
}
