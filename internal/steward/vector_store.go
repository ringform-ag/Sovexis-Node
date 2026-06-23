// Package steward - HNSW 向量索引 (PebbleDB 持久化)
//
// 每个记忆片段以 mem:{id} 为 key 存于 PebbleDB。
// HNSW 图在内存中维护，启动时从 PebbleDB 全量重建。
// 检索复杂度 O(log N)，支持并发读写。
package steward

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
)

// ── HNSW 图节点 ──

// HnswNode HNSW 图中一个节点
type HnswNode struct {
	MemoryID  string
	Vector    []float32
	SceneType string
	Timestamp int64
	Deleted   bool
	// 每层邻居索引 (0 = base layer)
	Neighbors [][]int
}

// HnswGraph HNSW 近似最近邻图
// M = 每层最大连接数, efConstruction = 插入时搜索宽度
type HnswGraph struct {
	M              int
	Mmax           int
	Mmax0          int
	efConstruction int
	ml             float64 // 层级归一化因子

	nodes       []*HnswNode
	entryPoint  int
	maxLevel    int
	mu          sync.RWMutex
}

// NewHnswGraph 创建 HNSW 图
func NewHnswGraph(m int, efConstruction int) *HnswGraph {
	g := &HnswGraph{
		M:              m,
		Mmax:           m,
		Mmax0:          m * 2, // base layer 双倍连接
		efConstruction: efConstruction,
		ml:             1.0 / math.Log(float64(m)),
		nodes:          make([]*HnswNode, 0),
		entryPoint:     -1,
		maxLevel:       -1,
	}
	return g
}

// Insert 插入节点到 HNSW 图
func (g *HnswGraph) Insert(memoryID string, vec []float32, sceneType string, ts int64) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	l := g.randomLevel()
	node := &HnswNode{
		MemoryID:  memoryID,
		Vector:    vec,
		SceneType: sceneType,
		Timestamp: ts,
		Neighbors: make([][]int, l+1),
	}
	idx := len(g.nodes)
	g.nodes = append(g.nodes, node)

	if g.entryPoint == -1 {
		g.entryPoint = idx
		g.maxLevel = l
		return idx
	}

	ep := g.entryPoint
	maxL := g.maxLevel

	// 从顶层向下搜索
	for lc := maxL; lc > l; lc-- {
		ep = g.searchLayer(vec, ep, 1, lc)[0]
	}

	// 从当前层向下逐层插入
	for lc := l; lc >= 0; lc-- {
		candidates := g.searchLayer(vec, ep, g.efConstruction, lc)
		m := g.Mmax
		if lc == 0 {
			m = g.Mmax0
		}
		neighbors := g.selectNeighbors(vec, candidates, m)
		node.Neighbors[lc] = neighbors
		// 反向连接
		for _, nb := range neighbors {
			g.addConnection(nb, idx, lc)
		}
		if len(candidates) > 0 {
			ep = candidates[0]
		}
	}

	if l > g.maxLevel {
		g.maxLevel = l
		g.entryPoint = idx
	}

	return idx
}

// Search 返回最近 k 个邻居的索引和距离
func (g *HnswGraph) Search(vec []float32, k int) []struct {
	Idx      int
	Distance float32
} {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if g.entryPoint == -1 {
		return nil
	}

	ef := k * 4
	if ef < 20 {
		ef = 20
	}

	ep := g.entryPoint
	for lc := g.maxLevel; lc > 0; lc-- {
		ep = g.searchLayer(vec, ep, 1, lc)[0]
	}

	candidates := g.searchLayer(vec, ep, ef, 0)
	result := make([]struct {
		Idx      int
		Distance float32
	}, 0, k)
	for _, idx := range candidates {
		if len(result) >= k {
			break
		}
		if g.nodes[idx].Deleted {
			continue
		}
		d := cosineDist(vec, g.nodes[idx].Vector)
		result = append(result, struct {
			Idx      int
			Distance float32
		}{idx, d})
	}
	return result
}

// Remove 标记节点为已删除
func (g *HnswGraph) Remove(idx int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if idx >= 0 && idx < len(g.nodes) {
		g.nodes[idx].Deleted = true
	}
}

// Count 返回活跃节点数
func (g *HnswGraph) Count() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	c := 0
	for _, n := range g.nodes {
		if !n.Deleted {
			c++
		}
	}
	return c
}

// Prune 清理已删除节点并重建图
func (g *HnswGraph) Prune() {
	g.mu.Lock()
	defer g.mu.Unlock()

	alive := make([]*HnswNode, 0)
	for _, n := range g.nodes {
		if !n.Deleted {
			alive = append(alive, n)
		}
	}
	g.nodes = alive
	g.entryPoint = -1
	g.maxLevel = -1

	// 重建
	for i, node := range g.nodes {
		node.Neighbors = nil // 清旧连接
		node.Neighbors = make([][]int, 0)
		if g.entryPoint == -1 {
			g.entryPoint = i
		}
		l := g.randomLevel()
		node.Neighbors = make([][]int, l+1)
		for lc := l; lc >= 0; lc-- {
			candidates := g.searchLayer(node.Vector, g.entryPoint, g.efConstruction, lc)
			m := g.Mmax
			if lc == 0 {
				m = g.Mmax0
			}
			neighbors := g.selectNeighbors(node.Vector, candidates, m)
			node.Neighbors[lc] = neighbors
			for _, nb := range neighbors {
				g.addConnection(nb, i, lc)
			}
		}
		if l > g.maxLevel {
			g.maxLevel = l
			g.entryPoint = i
		}
	}
}

// ── 内部 ──

func (g *HnswGraph) randomLevel() int {
	r := rand.Float64()
	return int(-math.Log(r) * g.ml)
}

func (g *HnswGraph) searchLayer(vec []float32, ep int, ef int, lc int) []int {
	visited := map[int]bool{ep: true}
	type pair struct {
		idx int
		d   float32
	}
	// 最小堆: candidates
	candidates := []pair{{ep, cosineDist(vec, g.nodes[ep].Vector)}}
	// 最大堆: results
	results := []pair{{ep, cosineDist(vec, g.nodes[ep].Vector)}}

	for len(candidates) > 0 {
		// 取最近候选
		best := 0
		for i := range candidates {
			if candidates[i].d < candidates[best].d {
				best = i
			}
		}
		c := candidates[best]
		candidates = append(candidates[:best], candidates[best+1:]...)

		// 如果最远结果比当前候选近，提前退出
		worstR := 0
		for i := range results {
			if results[i].d > results[worstR].d {
				worstR = i
			}
		}
		if len(results) >= ef && c.d > results[worstR].d {
			break
		}

		// 遍历邻居
		node := g.nodes[c.idx]
		for _, nb := range node.Neighbors[lc] {
			if visited[nb] {
				continue
			}
			visited[nb] = true
			d := cosineDist(vec, g.nodes[nb].Vector)
			if len(results) < ef || d < results[worstR].d {
				candidates = append(candidates, pair{nb, d})
				results = append(results, pair{nb, d})
				// 保持 results <= ef
				if len(results) > ef {
					worst := 0
					for i := range results {
						if results[i].d > results[worst].d {
							worst = i
						}
					}
					results = append(results[:worst], results[worst+1:]...)
				}
			}
		}
	}

	sort.Slice(results, func(i, j int) bool { return results[i].d < results[j].d })
	out := make([]int, len(results))
	for i, r := range results {
		out[i] = r.idx
	}
	return out
}

func (g *HnswGraph) selectNeighbors(vec []float32, candidates []int, m int) []int {
	type pair struct{ idx, d float32 }
	_ = pair{}
	if len(candidates) <= m {
		return candidates
	}
	// 取最近的 m 个
	type scored struct {
		idx int
		d   float32
	}
	list := make([]scored, len(candidates))
	for i, c := range candidates {
		list[i] = scored{c, cosineDist(vec, g.nodes[c].Vector)}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].d < list[j].d })
	out := make([]int, m)
	for i := 0; i < m; i++ {
		out[i] = list[i].idx
	}
	return out
}

func (g *HnswGraph) addConnection(from, to, lc int) {
	node := g.nodes[from]
	// 检查是否已连接
	for _, n := range node.Neighbors[lc] {
		if n == to {
			return
		}
	}
	node.Neighbors[lc] = append(node.Neighbors[lc], to)
	m := g.Mmax
	if lc == 0 {
		m = g.Mmax0
	}
	if len(node.Neighbors[lc]) > m {
		// 剪枝：保留最近的 m 个
		type scored struct {
			idx int
			d   float32
		}
		list := make([]scored, len(node.Neighbors[lc]))
		for i, nb := range node.Neighbors[lc] {
			list[i] = scored{nb, cosineDist(node.Vector, g.nodes[nb].Vector)}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].d < list[j].d })
		node.Neighbors[lc] = make([]int, m)
		for i := 0; i < m; i++ {
			node.Neighbors[lc][i] = list[i].idx
		}
	}
}

// ── VectorStore (HNSW + PebbleDB) ──

// VectorStore 向量存储引擎
// PebbleDB 持久化 + HNSW 内存索引
type VectorStore struct {
	db    *pebble.DB
	graph *HnswGraph
	// memoryID -> HNSW node index
	idMap  map[string]int
	mu     sync.RWMutex
}

const memPrefix = "mem:"

// OpenVectorStore 打开或创建向量存储
func OpenVectorStore(db *pebble.DB) (*VectorStore, error) {
	vs := &VectorStore{
		db:    db,
		graph: NewHnswGraph(16, 200),
		idMap: make(map[string]int),
	}

	// 从 PebbleDB 重建 HNSW 索引
	if err := vs.rebuildFromDB(); err != nil {
		return nil, fmt.Errorf("向量存储重建失败: %w", err)
	}

	return vs, nil
}

// rebuildFromDB 从 PebbleDB 全量重建 HNSW 图
func (vs *VectorStore) rebuildFromDB() error {
	prefix := []byte(memPrefix)
	iter, _ := vs.db.NewIter(&pebble.IterOptions{
		LowerBound: prefix,
		UpperBound: append(prefix, 0xFF),
	})
	defer iter.Close()

	for iter.First(); iter.Valid(); iter.Next() {
		var frag MemoryFragment
		if err := json.Unmarshal(iter.Value(), &frag); err != nil {
			continue
		}
		if len(frag.Vector) == 0 {
			continue
		}
		idx := vs.graph.Insert(frag.MemoryID, frag.Vector, frag.SceneType, frag.Timestamp)
		vs.idMap[frag.MemoryID] = idx
	}
	return iter.Error()
}

// Put 写入记忆片段 (PebbleDB + HNSW)
func (vs *VectorStore) Put(frag *MemoryFragment) error {
	key := []byte(memPrefix + frag.MemoryID)
	data, err := json.Marshal(frag)
	if err != nil {
		return err
	}

	vs.mu.Lock()
	defer vs.mu.Unlock()

	oldIdx, existed := vs.idMap[frag.MemoryID]
	if existed && len(frag.Vector) > 0 {
		vs.graph.Remove(oldIdx)
	}

	if err := vs.db.Set(key, data, pebble.Sync); err != nil {
		return err
	}

	if len(frag.Vector) > 0 {
		idx := vs.graph.Insert(frag.MemoryID, frag.Vector, frag.SceneType, frag.Timestamp)
		vs.idMap[frag.MemoryID] = idx
	}

	return nil
}

// Get 按 ID 获取记忆片段
func (vs *VectorStore) Get(memoryID string) (*MemoryFragment, error) {
	key := []byte(memPrefix + memoryID)
	val, closer, err := vs.db.Get(key)
	if err != nil {
		if err == pebble.ErrNotFound {
			return nil, fmt.Errorf("记忆未找到: %s", memoryID)
		}
		return nil, err
	}
	defer closer.Close()

	var frag MemoryFragment
	if err := json.Unmarshal(val, &frag); err != nil {
		return nil, err
	}
	return &frag, nil
}

// Delete 删除记忆片段 (PebbleDB + HNSW)
func (vs *VectorStore) Delete(memoryID string) error {
	vs.mu.Lock()
	defer vs.mu.Unlock()

	key := []byte(memPrefix + memoryID)
	if err := vs.db.Delete(key, pebble.Sync); err != nil {
		return err
	}

	if idx, ok := vs.idMap[memoryID]; ok {
		vs.graph.Remove(idx)
		delete(vs.idMap, memoryID)
	}
	return nil
}

// Search 向量检索 + 时间/场景过滤
func (vs *VectorStore) Search(
	queryVec []float32,
	sceneType string,
	since time.Time,
	limit int,
	boostScene bool,
) []*MemoryFragment {
	vs.mu.RLock()
	defer vs.mu.RUnlock()

	raw := vs.graph.Search(queryVec, limit*3)
	if len(raw) == 0 {
		return nil
	}

	result := make([]*MemoryFragment, 0, limit)
	for _, r := range raw {
		node := vs.graph.nodes[r.Idx]
		if node.Deleted {
			continue
		}
		frag, err := vs.Get(node.MemoryID)
		if err != nil {
			continue
		}
		// 时间过滤
		if !since.IsZero() && time.Unix(frag.Timestamp, 0).Before(since) {
			continue
		}
		// 场景过滤
		if sceneType != "" && boostScene {
			if frag.SceneType != sceneType {
				continue
			}
		}
		result = append(result, frag)
		if len(result) >= limit {
			break
		}
	}
	return result
}

// List 列出所有记忆 (按时间倒序)
func (vs *VectorStore) List(
	sceneType string,
	qualityLabel string,
	since time.Time,
	limit int,
) []*MemoryFragment {
	prefix := []byte(memPrefix)
	iter, _ := vs.db.NewIter(&pebble.IterOptions{
		LowerBound: prefix,
		UpperBound: append(prefix, 0xFF),
	})
	defer iter.Close()

	result := make([]*MemoryFragment, 0)
	for iter.First(); iter.Valid(); iter.Next() {
		var frag MemoryFragment
		if err := json.Unmarshal(iter.Value(), &frag); err != nil {
			continue
		}
		if sceneType != "" && frag.SceneType != sceneType {
			continue
		}
		if qualityLabel != "" && frag.QualityLabel != qualityLabel {
			continue
		}
		if !since.IsZero() && time.Unix(frag.Timestamp, 0).Before(since) {
			continue
		}
		result = append(result, &frag)
	}
	iter.Close()

	// 按时间倒序
	sort.Slice(result, func(i, j int) bool {
		return result[i].Timestamp > result[j].Timestamp
	})

	if limit > 0 && len(result) > limit {
		result = result[:limit]
	}
	return result
}

// Count 返回存储的记忆数量
func (vs *VectorStore) Count() int {
	return vs.graph.Count()
}

// Prune 清理已删除节点
func (vs *VectorStore) Prune() {
	vs.mu.Lock()
	defer vs.mu.Unlock()
	vs.graph.Prune()
	// 重建 idMap
	vs.idMap = make(map[string]int)
	for i, node := range vs.graph.nodes {
		if !node.Deleted {
			vs.idMap[node.MemoryID] = i
		}
	}
}

// Close 关闭向量存储
func (vs *VectorStore) Close() error {
	// HNSW 图不需要额外关闭
	return nil
}

// ── 距离函数 ──

func cosineDist(a, b []float32) float32 {
	if len(a) == 0 || len(b) == 0 {
		return 1.0
	}
	var dot, normA, normB float32
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA == 0 || normB == 0 {
		return 1.0
	}
	cos := dot / float32(math.Sqrt(float64(normA))*math.Sqrt(float64(normB)))
	return 1.0 - cos // 距离 = 1 - cos
}

// PseudoEmbedding 用文本哈希生成伪向量 (仅开发测试用，不在生产路径使用)
func PseudoEmbedding(text string, dim int) []float32 {
	if dim <= 0 {
		dim = 384
	}
	b := []byte(text)
	vec := make([]float32, dim)
	for i := 0; i < dim; i++ {
		pos := i % len(b)
		vec[i] = float32(b[pos])/255.0 - 0.5
	}
	// 简单归一化
	var norm float32
	for _, v := range vec {
		norm += v * v
	}
	if norm > 0 {
		norm = float32(math.Sqrt(float64(norm)))
		for i := range vec {
			vec[i] /= norm
		}
	}
	return vec
}

// ── Debug helpers ──

// DebugDump dumps internal IDs & counts for debugging
func (vs *VectorStore) DebugDump() map[string]interface{} {
	vs.mu.RLock()
	defer vs.mu.RUnlock()
	return map[string]interface{}{
		"graph_nodes":   len(vs.graph.nodes),
		"graph_alive":   vs.graph.Count(),
		"graph_maxLevel": vs.graph.maxLevel,
		"graph_entry":    vs.graph.entryPoint,
		"idMap_size":     len(vs.idMap),
	}
}

// init seeds random for HNSW level generation
func init() {
	rand.Seed(time.Now().UnixNano())
}
