// Package payment implements the Node-side transaction ledger.
// Node is the sole final confirmer of transactions.
// PENDING transactions are automatically cancelled on Node restart.
package payment

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/cockroachdb/pebble"
)

// TxStatus transaction status
type TxStatus string

const (
	TxPending   TxStatus = "PENDING"
	TxConfirmed TxStatus = "CONFIRMED"
	TxCancelled TxStatus = "CANCELLED"
	TxRejected  TxStatus = "REJECTED"
)

// SignedTransaction a fully signed transaction
type SignedTransaction struct {
	TxId      string  `json:"txId"`
	FromDid   string  `json:"fromDid"`
	ToDid     string  `json:"toDid"`
	Amount    float64 `json:"amount"`
	Nonce     int64   `json:"nonce"`
	Signature string  `json:"signature"`
	Status    TxStatus `json:"status"`
	Timestamp int64   `json:"timestamp"`
}

const (
	dbName       = "ledger"
	txBucket     = "tx"
	nonceBucket  = "nonce"
	balanceBucket = "balance"
	defaultBalance = 1000.0
)

// Ledger manages transactions and balances with Pebble persistence.
type Ledger struct {
	mu          sync.RWMutex
	db          *pebble.DB
	keyResolver func(did string) ed25519.PublicKey // P0-1: injected key resolver
}

// SetKeyResolver injects a DID→Ed25519 public key resolver.
// Must be called before any transaction submission.
func (l *Ledger) SetKeyResolver(r func(did string) ed25519.PublicKey) {
	l.keyResolver = r
}

// NewLedger creates a ledger backed by Pebble in dataDir.
// On startup, cancels all PENDING transactions.
func NewLedger(dataDir string) (*Ledger, error) {
	dbDir := filepath.Join(dataDir, dbName)
	if err := os.MkdirAll(dbDir, 0700); err != nil {
		return nil, fmt.Errorf("create ledger dir: %w", err)
	}
	db, err := pebble.Open(dbDir, nil)
	if err != nil {
		return nil, fmt.Errorf("open ledger db: %w", err)
	}
	l := &Ledger{db: db}

	// Cancel all PENDING transactions on startup
	if err := l.cancelPendingOnStartup(); err != nil {
		db.Close()
		return nil, fmt.Errorf("cancel pending on startup: %w", err)
	}
	return l, nil
}

func (l *Ledger) cancelPendingOnStartup() error {
	iter, err := l.db.NewIter(nil)
	if err != nil {
		return err
	}
	defer iter.Close()

	prefix := []byte(txBucket + "/")
	var toCancel []string
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		key := string(iter.Key())
		if len(key) <= len(prefix) {
			continue
		}
		var tx SignedTransaction
		if err := json.Unmarshal(iter.Value(), &tx); err != nil {
			continue
		}
		if tx.Status == TxPending {
			toCancel = append(toCancel, key)
		}
	}
	for _, key := range toCancel {
		if err := l.cancelTxByKey(key); err != nil {
			return err
		}
	}
	return nil
}

func (l *Ledger) cancelTxByKey(key string) error {
	val, closer, err := l.db.Get([]byte(key))
	if err != nil {
		return err
	}
	defer closer.Close()

	var tx SignedTransaction
	if err := json.Unmarshal(val, &tx); err != nil {
		return err
	}
	tx.Status = TxCancelled
	data, _ := json.Marshal(tx)
	return l.db.Set([]byte(key), data, pebble.Sync)
}

// SubmitTransaction validates and stores a signed transaction.
func (l *Ledger) SubmitTransaction(tx SignedTransaction) (TxStatus, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if tx.TxId == "" || tx.FromDid == "" || tx.ToDid == "" {
		return TxRejected, errors.New("missing required fields")
	}
	if tx.Amount <= 0 {
		return TxRejected, errors.New("amount must be positive")
	}

	// Verify Ed25519 signature
	sigBytes, err := base64.StdEncoding.DecodeString(tx.Signature)
	if err != nil {
		return TxRejected, fmt.Errorf("invalid signature encoding: %w", err)
	}

	// Build transaction digest: SHA-256(txId|fromDid|toDid|amount|nonce)
	digest := buildTxDigest(tx.TxId, tx.FromDid, tx.ToDid, tx.Amount, tx.Nonce)
	hash := sha256.Sum256(digest)

	// Resolve fromDid -> Ed25519 public key (via local peer registry or P2P)
	pubKey := l.resolvePubKey(tx.FromDid)
	if pubKey == nil {
		return TxRejected, fmt.Errorf("cannot verify signature: unknown did %s", tx.FromDid)
	}

	if !ed25519.Verify(pubKey, hash[:], sigBytes) {
		return TxRejected, errors.New("invalid signature")
	}

	// Verify nonce continuity
	currentNonce := l.getNonce(tx.FromDid)
	if tx.Nonce != currentNonce+1 {
		return TxRejected, fmt.Errorf("invalid nonce: expected %d, got %d", currentNonce+1, tx.Nonce)
	}

	// Verify balance sufficiency
	balance := l.getBalance(tx.FromDid)
	if balance < tx.Amount {
		return TxRejected, fmt.Errorf("insufficient balance: %.2f < %.2f", balance, tx.Amount)
	}

	tx.Status = TxPending
	data, err := json.Marshal(tx)
	if err != nil {
		return TxRejected, fmt.Errorf("marshal tx: %w", err)
	}

	txKey := makeTxKey(tx.TxId)
	if err := l.db.Set(txKey, data, pebble.Sync); err != nil {
		return TxRejected, fmt.Errorf("store tx: %w", err)
	}

	// Bump nonce
	l.setNonce(tx.FromDid, tx.Nonce)

	return TxPending, nil
}

// ConfirmTransaction confirms a PENDING transaction, updating balances.
func (l *Ledger) ConfirmTransaction(txId string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	txKey := makeTxKey(txId)
	val, closer, err := l.db.Get(txKey)
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) {
			return errors.New("transaction not found")
		}
		return err
	}
	defer closer.Close()

	var tx SignedTransaction
	if err := json.Unmarshal(val, &tx); err != nil {
		return err
	}
	if tx.Status != TxPending {
		return fmt.Errorf("cannot confirm tx in status %s", tx.Status)
	}

	// Update balances
	fromBal := l.getBalance(tx.FromDid)
	l.setBalance(tx.FromDid, fromBal-tx.Amount)
	toBal := l.getBalance(tx.ToDid)
	l.setBalance(tx.ToDid, toBal+tx.Amount)

	// Update status
	tx.Status = TxConfirmed
	data, _ := json.Marshal(tx)
	return l.db.Set(txKey, data, pebble.Sync)
}

// CancelTransaction cancels a PENDING transaction.
func (l *Ledger) CancelTransaction(txId string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	txKey := makeTxKey(txId)
	val, closer, err := l.db.Get(txKey)
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) {
			return errors.New("transaction not found")
		}
		return err
	}
	defer closer.Close()

	var tx SignedTransaction
	if err := json.Unmarshal(val, &tx); err != nil {
		return err
	}
	if tx.Status != TxPending {
		return fmt.Errorf("cannot cancel tx in status %s", tx.Status)
	}
	tx.Status = TxCancelled
	data, _ := json.Marshal(tx)
	return l.db.Set(txKey, data, pebble.Sync)
}

// GetBalance returns the current balance for a DID.
func (l *Ledger) GetBalance(did string) float64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.getBalance(did)
}

// GetNonce returns the current nonce for a DID.
func (l *Ledger) GetNonce(did string) int64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.getNonce(did)
}

// GetPendingTransactions returns all PENDING transactions for a DID.
func (l *Ledger) GetPendingTransactions(did string) ([]SignedTransaction, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.listTxs(did, TxPending)
}

// GetTransactionHistory returns transaction history for a DID.
func (l *Ledger) GetTransactionHistory(did string) ([]SignedTransaction, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.listTxs(did, "")
}

// GetTransaction returns a single transaction by ID.
func (l *Ledger) GetTransaction(txId string) (*SignedTransaction, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	txKey := makeTxKey(txId)
	val, closer, err := l.db.Get(txKey)
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) {
			return nil, errors.New("transaction not found")
		}
		return nil, err
	}
	defer closer.Close()

	var tx SignedTransaction
	if err := json.Unmarshal(val, &tx); err != nil {
		return nil, err
	}
	return &tx, nil
}

// Close closes the ledger database.
func (l *Ledger) Close() error {
	return l.db.Close()
}

// ── Signature Helpers ──

// buildTxDigest builds the transaction digest for signing/verification.
func buildTxDigest(txId, fromDid, toDid string, amount float64, nonce int64) []byte {
	return []byte(fmt.Sprintf("%s|%s|%s|%.2f|%d", txId, fromDid, toDid, amount, nonce))
}

// resolvePubKey resolves a DID to its Ed25519 public key.
// Current implementation: returns nil for unknown DIDs; real deployment should
// look up peer registry or P2P network for the key.
func (l *Ledger) resolvePubKey(did string) ed25519.PublicKey {
	if l.keyResolver != nil {
		return l.keyResolver(did)
	}
	return nil
}

// ── Internal helpers ──

func makeTxKey(txId string) []byte {
	h := sha256.Sum256([]byte(txId))
	return []byte(txBucket + "/" + fmt.Sprintf("%x", h))
}

func makeNonceKey(did string) []byte {
	return []byte(nonceBucket + "/" + did)
}

func makeBalanceKey(did string) []byte {
	return []byte(balanceBucket + "/" + did)
}

func (l *Ledger) getNonce(did string) int64 {
	val, closer, err := l.db.Get(makeNonceKey(did))
	if err != nil {
		return 0
	}
	defer closer.Close()
	var n int64
	json.Unmarshal(val, &n)
	return n
}

func (l *Ledger) setNonce(did string, nonce int64) {
	key := makeNonceKey(did)
	data, _ := json.Marshal(nonce)
	l.db.Set(key, data, pebble.Sync)
}

func (l *Ledger) getBalance(did string) float64 {
	val, closer, err := l.db.Get(makeBalanceKey(did))
	if err != nil {
		return defaultBalance
	}
	defer closer.Close()
	var b float64
	json.Unmarshal(val, &b)
	return b
}

func (l *Ledger) setBalance(did string, balance float64) {
	key := makeBalanceKey(did)
	data, _ := json.Marshal(balance)
	l.db.Set(key, data, pebble.Sync)
}

func (l *Ledger) listTxs(did string, statusFilter TxStatus) ([]SignedTransaction, error) {
	iter, err := l.db.NewIter(nil)
	if err != nil {
		return nil, err
	}
	defer iter.Close()

	var result []SignedTransaction
	prefix := []byte(txBucket + "/")
	for iter.SeekGE(prefix); iter.Valid(); iter.Next() {
		key := string(iter.Key())
		if len(key) <= len(prefix) {
			continue
		}
		var tx SignedTransaction
		if err := json.Unmarshal(iter.Value(), &tx); err != nil {
			continue
		}
		if did != "" && tx.FromDid != did && tx.ToDid != did {
			continue
		}
		if statusFilter != "" && tx.Status != statusFilter {
			continue
		}
		result = append(result, tx)
	}
	return result, nil
}
