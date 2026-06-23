package api

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/sovexis/node/internal/payment"
)

// ── P1.0 Payment Gateway ──

type submitTxRequest struct {
	TxId      string  `json:"txId" binding:"required"`
	FromDid   string  `json:"fromDid" binding:"required"`
	ToDid     string  `json:"toDid" binding:"required"`
	Amount    float64 `json:"amount" binding:"required"`
	Nonce     int64   `json:"nonce" binding:"required"`
	Signature string  `json:"signature" binding:"required"`
}

type submitTxResponse struct {
	TxId   string           `json:"txId"`
	Status payment.TxStatus `json:"status"`
	Reason string           `json:"reason,omitempty"`
}

type txStatusResponse struct {
	TxId      string           `json:"txId"`
	FromDid   string           `json:"fromDid"`
	ToDid     string           `json:"toDid"`
	Amount    float64          `json:"amount"`
	Status    payment.TxStatus `json:"status"`
	Timestamp int64            `json:"timestamp"`
}

// handlePaymentSubmit POST /payment/submit
func (s *Server) handlePaymentSubmit(c *gin.Context) {
	if s.deps.Ledger == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "payment gateway not initialized"})
		return
	}

	var req submitTxRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	tx := payment.SignedTransaction{
		TxId:      req.TxId,
		FromDid:   req.FromDid,
		ToDid:     req.ToDid,
		Amount:    req.Amount,
		Nonce:     req.Nonce,
		Signature: req.Signature,
		Timestamp: timeNow(),
	}

	status, err := s.deps.Ledger.SubmitTransaction(tx)
	if err != nil {
		log.Printf("[Payment] submit rejected: tx=%s reason=%v", req.TxId, err)
		c.JSON(http.StatusOK, submitTxResponse{
			TxId:   req.TxId,
			Status: payment.TxRejected,
			Reason: err.Error(),
		})
		return
	}

	if s.deps.SecureLogger != nil {
		s.deps.SecureLogger.Info("payment", "tx submitted: "+req.TxId+" from="+req.FromDid+" amount="+formatAmount(req.Amount))
	}

	log.Printf("[Payment] tx submitted: %s status=%s", req.TxId, status)
	c.JSON(http.StatusOK, submitTxResponse{
		TxId:   req.TxId,
		Status: status,
	})

	// Push real-time notification via WebSocket
	PushPaymentPending("交易待确认",
		formatAmount(req.Amount)+" AGT 等待节点确认",
		req.TxId)
}

// handlePaymentStatus GET /payment/status/:txId
func (s *Server) handlePaymentStatus(c *gin.Context) {
	if s.deps.Ledger == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "payment gateway not initialized"})
		return
	}

	txId := c.Param("txId")
	tx, err := s.deps.Ledger.GetTransaction(txId)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "transaction not found"})
		return
	}

	c.JSON(http.StatusOK, txStatusResponse{
		TxId:      tx.TxId,
		FromDid:   tx.FromDid,
		ToDid:     tx.ToDid,
		Amount:    tx.Amount,
		Status:    tx.Status,
		Timestamp: tx.Timestamp,
	})
}

// handlePaymentPending GET /payment/pending
func (s *Server) handlePaymentPending(c *gin.Context) {
	if s.deps.Ledger == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "payment gateway not initialized"})
		return
	}

	did := c.Query("did")
	txs, err := s.deps.Ledger.GetPendingTransactions(did)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query failed"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"transactions": txs,
		"count":        len(txs),
	})
}

// handlePaymentCancel POST /payment/cancel/:txId
func (s *Server) handlePaymentCancel(c *gin.Context) {
	if s.deps.Ledger == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "payment gateway not initialized"})
		return
	}

	txId := c.Param("txId")
	if err := s.deps.Ledger.CancelTransaction(txId); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if s.deps.SecureLogger != nil {
		s.deps.SecureLogger.Info("payment", "tx cancelled: "+txId)
	}

	c.JSON(http.StatusOK, gin.H{"status": "cancelled", "txId": txId})
}

// handlePaymentHistory GET /payment/history/:did
func (s *Server) handlePaymentHistory(c *gin.Context) {
	if s.deps.Ledger == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "payment gateway not initialized"})
		return
	}

	did := c.Param("did")
	txs, err := s.deps.Ledger.GetTransactionHistory(did)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query failed"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"transactions": txs,
		"count":        len(txs),
	})
}

// handlePaymentBalance GET /payment/balance/:did
func (s *Server) handlePaymentBalance(c *gin.Context) {
	if s.deps.Ledger == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "payment gateway not initialized"})
		return
	}

	did := c.Param("did")
	balance := s.deps.Ledger.GetBalance(did)
	c.JSON(http.StatusOK, gin.H{
		"did":     did,
		"balance": balance,
	})
}

func timeNow() int64 {
	return time.Now().Unix()
}

func formatAmount(a float64) string {
	data, _ := json.Marshal(a)
	return string(data)
}
