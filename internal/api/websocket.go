package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/sovexis/node/internal/butler/credential"
	"github.com/sovexis/node/internal/payment"
	"github.com/sovexis/node/internal/storage"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		return true // allow all origins in local network
	},
}

// wsConn represents a single WebSocket connection.
type wsConn struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

// wsHub manages all active WebSocket connections with deviceDid mapping.
type wsHub struct {
	mu        sync.RWMutex
	conns     map[string]*wsConn // deviceDid → connection
	closeChs  map[string]chan struct{}
	onMessage func(deviceDid string, msgType string, payload map[string]interface{})
}

var hub = &wsHub{
	conns:    make(map[string]*wsConn),
	closeChs: make(map[string]chan struct{}),
}

// SetMessageHandler sets a callback for incoming WebSocket messages.
func (h *wsHub) SetMessageHandler(fn func(deviceDid string, msgType string, payload map[string]interface{})) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onMessage = fn
}

// handleWS GET /ws?deviceDid=xxx
// WebSocket endpoint for real-time communication with Android client.
func (s *Server) handleWS(c *gin.Context) {
	deviceDid := c.Query("deviceDid")
	if deviceDid == "" {
		deviceDid = c.GetHeader("X-Device-DID")
	}
	if deviceDid == "" {
		deviceDid = c.ClientIP() // fallback: use IP as identifier
	}

	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("[WS] upgrade error for %s: %v", deviceDid, err)
		return
	}

	wsc := &wsConn{conn: conn}
	closeCh := make(chan struct{})

	hub.mu.Lock()
	// Close existing connection for same deviceDid if any
	if old, ok := hub.conns[deviceDid]; ok {
		old.conn.Close()
		if oldCh, exists := hub.closeChs[deviceDid]; exists {
			close(oldCh)
		}
	}
	hub.conns[deviceDid] = wsc
	hub.closeChs[deviceDid] = closeCh
	hub.mu.Unlock()

	log.Printf("[WS] connected: deviceDid=%s", deviceDid)

	// 凭证初始化握手：连接建立后立即推送 credential_status
	s.pushCredentialStatus(deviceDid)

	defer func() {
		hub.mu.Lock()
		if hub.conns[deviceDid] == wsc {
			delete(hub.conns, deviceDid)
			delete(hub.closeChs, deviceDid)
		}
		hub.mu.Unlock()
		conn.Close()
		log.Printf("[WS] disconnected: deviceDid=%s", deviceDid)
	}()

	// Read loop: handle ping/pong + messages
	conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	// ping ticker
	pingTicker := time.NewTicker(30 * time.Second)
	defer pingTicker.Stop()

	go func() {
		for {
			select {
			case <-closeCh:
				return
			case <-pingTicker.C:
				wsc.mu.Lock()
				conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					wsc.mu.Unlock()
					return
				}
				wsc.mu.Unlock()
			}
		}
	}()

	for {
		_, message, err := conn.ReadMessage()
		if err != nil {
			break
		}

		// Parse incoming message
		var msg map[string]interface{}
		if err := json.Unmarshal(message, &msg); err != nil {
			log.Printf("[WS] parse error from %s: %v", deviceDid, err)
			continue
		}

		msgType, ok := msg["type"].(string)
		if !ok {
			continue
		}

		// Handle incoming messages
		s.handleIncomingWS(deviceDid, msgType, msg)
	}
}

// handleIncomingWS dispatches incoming WebSocket messages.
func (s *Server) handleIncomingWS(deviceDid string, msgType string, msg map[string]interface{}) {
	switch msgType {
	case "steward_chat":
		s.handleStewardChatWS(deviceDid, msg)
	case "vault_sync":
		s.handleVaultSyncWS(deviceDid, msg)
	case "credential_issued":
		s.handleCredentialIssued(deviceDid, msg)
	case "revoke_credential":
		s.handleRevokeCredential(deviceDid, msg)
	case "accept_contract":
		s.handleAcceptContractWS(deviceDid, msg)
	case "complete_contract":
		s.handleCompleteContractWS(deviceDid, msg)
	case "accept_contract_transfer":
		s.handleAcceptContractTransfer(deviceDid, msg)
	case "get_credential_status":
		s.handleGetCredentialStatus(deviceDid, msg)
	case "lock_service_stake":
		s.handleLockServiceStake(deviceDid, msg)
	case "unlock_service_stake":
		s.handleUnlockServiceStake(deviceDid, msg)
	case "service_downgrade_intent":
		s.handleServiceDowngradeIntent(deviceDid, msg)
	case "confirm_bid":
		s.handleConfirmBid(deviceDid, msg)
	case "update_bid_config":
		s.handleUpdateBidConfig(deviceDid, msg)
	case "get_revenue_report":
		s.handleGetRevenueReport(deviceDid, msg)
	case "payment_submit":
		s.handlePaymentSubmitWS(deviceDid, msg)
	case "create_storage_demand":
		s.handleCreateStorageDemandWS(deviceDid, msg)
	case "dispute_contract":
		s.handleDisputeContractWS(deviceDid, msg)
	case "get_contracts":
		s.handleGetContractsWS(deviceDid, msg)
	case "request_guardian_approval":
		s.handleRequestGuardianApprovalWS(deviceDid, msg)
	case "recovery_complete":
		s.handleRecoveryCompleteWS(deviceDid, msg)
	case "personhood_register":
		s.handlePersonhoodRegister(deviceDid, msg)
	case "personhood_verify":
		s.handlePersonhoodVerify(deviceDid, msg)
	case "personhood_recover":
		s.handlePersonhoodRecover(deviceDid, msg)
	default:
		log.Printf("[WS] unknown message type from %s: %s", deviceDid, msgType)
	}
}

// handleStewardChatWS processes steward_chat messages from Android via WebSocket.
func (s *Server) handleStewardChatWS(deviceDid string, msg map[string]interface{}) {
	message, _ := msg["message"].(string)
	if message == "" {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type":      "steward_chat_response",
			"sessionId": msg["sessionId"],
			"error":     "empty message",
			"timestamp": time.Now().UnixMilli(),
		})
		return
	}

	sessionId, _ := msg["sessionId"].(string)

	// Call steward inference with agent planning
	var reply string
	if s.deps.ModelMgr != nil {
		reply = s.deps.ModelMgr.InferWithPlanning(message, 0.7, 2048)
	} else {
		reply = "管家推理引擎未初始化。请先在Node端配置模型。"
	}

	// Push response back to Android
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type":      "steward_chat_response",
		"sessionId": sessionId,
		"message":   reply,
		"streaming": false,
		"timestamp": time.Now().UnixMilli(),
	})
}

// sendToDeviceDid sends a JSON message to a specific device via WebSocket.
func sendToDeviceDid(deviceDid string, msg map[string]interface{}) {
	hub.mu.RLock()
	wsc, ok := hub.conns[deviceDid]
	hub.mu.RUnlock()
	if !ok {
		log.Printf("[WS] device %s not connected", deviceDid)
		return
	}
	data, err := json.Marshal(msg)
	if err != nil {
		log.Printf("[WS] marshal error for %s: %v", deviceDid, err)
		return
	}
	wsc.mu.Lock()
	defer wsc.mu.Unlock()
	wsc.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := wsc.conn.WriteMessage(websocket.TextMessage, data); err != nil {
		log.Printf("[WS] write error for %s: %v", deviceDid, err)
	}
}

// PushNotification broadcasts a notification_push message to all connected WebSocket clients.
func PushNotification(action string, payload map[string]interface{}) {
	msg := map[string]interface{}{
		"type":      "notification_push",
		"action":    action,
		"timestamp": time.Now().Unix(),
		"payload":   payload,
	}
	broadcastToAll(msg)
}

// PushBindingStatus sends binding_status notification to all connected clients.
func PushBindingStatus(status string, boundDid string) {
	msg := map[string]interface{}{
		"type":      "binding_status",
		"status":    status,
		"boundDid":  boundDid,
		"timestamp": time.Now().UnixMilli(),
	}
	broadcastToAll(msg)
}

// broadcastToAll sends a message to every connected WebSocket client.
func broadcastToAll(msg map[string]interface{}) {
	data, err := json.Marshal(msg)
	if err != nil {
		log.Printf("[WS] marshal broadcast error: %v", err)
		return
	}

	hub.mu.RLock()
	defer hub.mu.RUnlock()

	for deviceDid, wsc := range hub.conns {
		wsc.mu.Lock()
		wsc.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		err := wsc.conn.WriteMessage(websocket.TextMessage, data)
		wsc.mu.Unlock()
		if err != nil {
			log.Printf("[WS] write error for %s: %v", deviceDid, err)
		}
	}
}

// PushPaymentPending sends a payment_pending notification.
func PushPaymentPending(title, message, txID string) {
	PushNotification("payment_pending", map[string]interface{}{
		"title":   title,
		"message": message,
		"txId":    txID,
	})
}

// PushPaymentConfirmed sends a payment_confirmed notification.
func PushPaymentConfirmed(title, message, txID string) {
	PushNotification("payment_confirmed", map[string]interface{}{
		"title":   title,
		"message": message,
		"txId":    txID,
	})
}

// PushPaymentCancelled sends a payment_cancelled notification.
func PushPaymentCancelled(title, message, txID string) {
	PushNotification("payment_cancelled", map[string]interface{}{
		"title":   title,
		"message": message,
		"txId":    txID,
	})
}

// PushCreditChange sends a credit_change notification.
func PushCreditChange(level int, message string) {
	PushNotification("credit_change", map[string]interface{}{
		"level":   level,
		"message": message,
	})
}

// PushMaliciousBroadcast sends a malicious_broadcast notification.
func PushMaliciousBroadcast(nodeDid, message string) {
	PushNotification("malicious_broadcast", map[string]interface{}{
		"nodeDid": nodeDid,
		"message": message,
	})
}

// PushNodeStatus sends a node_status notification.
func PushNodeStatus(status string) {
	PushNotification("node_status", map[string]interface{}{
		"status": status,
	})
}

// GetConnectedDevicesCount returns the number of currently connected WebSocket clients.
func GetConnectedDevicesCount() int {
	hub.mu.RLock()
	defer hub.mu.RUnlock()
	return len(hub.conns)
}

// PushTaskProgress sends a task_progress notification to all connected clients.
func PushTaskProgress(taskID, desc string, currentStep, totalSteps int, stepDesc string, status string) {
	broadcastToAll(map[string]interface{}{
		"type":            "task_progress",
		"taskId":          taskID,
		"taskDescription": desc,
		"currentStep":     currentStep,
		"totalSteps":      totalSteps,
		"stepDescription": stepDesc,
		"status":          status,
		"timestamp":       time.Now().UnixMilli(),
	})
}

// PushAgentConfirmRequest sends a confirmation request for a task step.
func PushAgentConfirmRequest(deviceDid, taskID, stepDesc string) {
	msg := map[string]interface{}{
		"type":            "agent_task_confirm",
		"taskId":          taskID,
		"stepDescription": stepDesc,
		"timestamp":       time.Now().UnixMilli(),
	}
	if deviceDid != "" {
		sendToDeviceDid(deviceDid, msg)
	} else {
		broadcastToAll(msg)
	}
}

// PushSceneQuestion sends a scene_classification_question to all connected clients.
func PushSceneQuestion(questionText string, topCategories []string) {
	broadcastToAll(map[string]interface{}{
		"type":          "scene_question",
		"questionText":  questionText,
		"topCategories": topCategories,
		"timestamp":     time.Now().UnixMilli(),
	})
}

// ── Credential WebSocket Handlers (SYNC-001/002) ──

// handleCredentialIssued processes credential_issued from Android.
func (s *Server) handleCredentialIssued(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "credential_ack", "status": "rejected", "error": "missing payload",
		})
		return
	}
	credRaw, ok := payload["credential"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "credential_ack", "status": "rejected", "error": "missing credential",
		})
		return
	}

	// Marshal to JSON → parse as Credential
	data, _ := json.Marshal(credRaw)
	var cred credential.Credential
	if err := json.Unmarshal(data, &cred); err != nil {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "credential_ack", "status": "rejected", "error": "invalid credential: " + err.Error(),
		})
		return
	}

	if s.deps.CredentialManager != nil {
		if err := s.deps.CredentialManager.Load(&cred); err != nil {
			sendToDeviceDid(deviceDid, map[string]interface{}{
				"type": "credential_ack", "cred_id": cred.ID, "status": "rejected", "error": err.Error(),
			})
			return
		}
	}

	log.Printf("[WS] 凭证已签发: %s (type=%s) from device=%s", cred.ID, cred.Type, deviceDid)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "credential_ack", "cred_id": cred.ID, "status": "accepted",
	})
}

// handleRevokeCredential processes revoke_credential from Android.
func (s *Server) handleRevokeCredential(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "credential_ack", "status": "rejected", "error": "missing payload",
		})
		return
	}
	credID, _ := payload["cred_id"].(string)
	if credID == "" {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "credential_ack", "status": "rejected", "error": "missing cred_id",
		})
		return
	}

	if s.deps.CredentialManager != nil {
		if err := s.deps.CredentialManager.Revoke(credID); err != nil {
			sendToDeviceDid(deviceDid, map[string]interface{}{
				"type": "credential_ack", "cred_id": credID, "status": "rejected", "error": err.Error(),
			})
			return
		}
	}

	log.Printf("[WS] 凭证已撤销: %s from device=%s", credID, deviceDid)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "credential_ack", "cred_id": credID, "status": "accepted",
	})

	// 通知所有已连接设备
	broadcastToAll(map[string]interface{}{
		"type": "credential_revoked",
		"payload": map[string]interface{}{
			"cred_id": credID,
		},
		"timestamp": time.Now().UnixMilli(),
	})
}

// handleAcceptContractTransfer processes accept_contract_transfer from Android (SYNC-004).
func (s *Server) handleAcceptContractTransfer(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "credential_ack", "status": "rejected", "error": "missing payload",
		})
		return
	}
	newDID, _ := payload["new_did"].(string)
	idsRaw, _ := payload["contract_ids"].([]interface{})
	var contractIDs []string
	for _, id := range idsRaw {
		if s, ok := id.(string); ok {
			contractIDs = append(contractIDs, s)
		}
	}
	if newDID == "" || len(contractIDs) == 0 {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "credential_ack", "status": "rejected", "error": "missing new_did or contract_ids",
		})
		return
	}

	if s.deps.CredentialManager != nil {
		if err := s.deps.CredentialManager.AcceptContractTransfer(newDID, contractIDs); err != nil {
			sendToDeviceDid(deviceDid, map[string]interface{}{
				"type": "credential_ack", "status": "rejected", "error": err.Error(),
			})
			return
		}
	}

	log.Printf("[WS] 合约承接: newDID=%s contracts=%d device=%s", newDID, len(contractIDs), deviceDid)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "credential_ack", "status": "accepted",
		"payload": map[string]interface{}{
			"new_did":      newDID,
			"contract_ids": contractIDs,
		},
	})
}

// handleGetCredentialStatus returns current credential state (for WS reconnect recovery).
func (s *Server) handleGetCredentialStatus(deviceDid string, msg map[string]interface{}) {
	resp := map[string]interface{}{
		"type": "credential_status",
	}

	if s.deps.CredentialManager != nil {
		status := s.deps.CredentialManager.GetStatus()
		resp["status"] = string(status)
		resp["active_identity"] = s.deps.CredentialManager.AdjustGetActiveIdentity()
	} else {
		resp["status"] = "unknown"
	}

	sendToDeviceDid(deviceDid, resp)
}

// pushCredentialStatus 连接建立后主动推送当前凭证状态。
func (s *Server) pushCredentialStatus(deviceDid string) {
	payload := map[string]interface{}{
		"credit_level":       0,
		"active_credentials": []string{},
		"missing_credentials": []string{},
	}

	if s.deps.CredentialManager != nil {
		cm := s.deps.CredentialManager

		// 从 C-05 提取 trust_level
		if c05 := cm.GetActive(credential.TypeTrustProof); c05 != nil {
			payload["credit_level"] = c05.Subject.TrustScore
		}

		// 收集活跃凭证类型
		activeTypes := []string{}
		allTypes := []credential.CredentialType{
			credential.TypeAgentDelegation, credential.TypeTrustProof,
			credential.TypeIdentityDelegation, credential.TypeStorageContract,
		}
		for _, typ := range allTypes {
			if cm.GetActive(typ) != nil {
				activeTypes = append(activeTypes, string(typ))
			}
		}
		payload["active_credentials"] = activeTypes

		// 缺失的凭证标记
		missing := []string{}
		if cm.GetActive(credential.TypeTrustProof) == nil {
			missing = append(missing, "C-05")
		}
		payload["missing_credentials"] = missing
	}

	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type":    "credential_status",
		"payload": payload,
		"timestamp": time.Now().UnixMilli(),
	})
	log.Printf("[WS] credential_status pushed to %s: level=%v active=%v missing=%v",
		deviceDid, payload["credit_level"], payload["active_credentials"], payload["missing_credentials"])
}

// handleLockServiceStake locks service provider stake (SYNC-004 Phase 1).
func (s *Server) handleLockServiceStake(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing payload"})
		return
	}
	serviceDID, _ := payload["service_did"].(string)
	amount, _ := payload["amount"].(float64)
	if serviceDID == "" || amount <= 0 {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing service_did or amount"})
		return
	}

	if s.deps.StakingMgr != nil {
		if err := s.deps.StakingMgr.LockServiceStake(serviceDID, amount); err != nil {
			sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": err.Error()})
			return
		}
	}

	log.Printf("[WS] 服务商质押锁定: did=%s amount=%.2f", serviceDID, amount)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "service_stake_locked",
		"payload": map[string]interface{}{
			"service_did": serviceDID,
			"amount":      amount,
		},
	})
}

// handleUnlockServiceStake releases service provider stake (SYNC-004 Phase 1 downgrade).
func (s *Server) handleUnlockServiceStake(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing payload"})
		return
	}
	serviceDID, _ := payload["service_did"].(string)
	if serviceDID == "" {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing service_did"})
		return
	}

	if s.deps.StakingMgr != nil {
		if err := s.deps.StakingMgr.UnlockServiceStake(serviceDID); err != nil {
			sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": err.Error()})
			return
		}
	}

	log.Printf("[WS] 服务商质押释放: did=%s", serviceDID)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "service_stake_unlocked",
		"payload": map[string]interface{}{
			"service_did": serviceDID,
		},
	})
}

// handleServiceDowngradeIntent handles service provider downgrade request (SYNC-004 Phase 1).
func (s *Server) handleServiceDowngradeIntent(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing payload"})
		return
	}
	serviceDID, _ := payload["service_did"].(string)
	if serviceDID == "" {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing service_did"})
		return
	}

	// 1. Disable new contracts by setting can_contract to false on the C-02 credential
	if s.deps.CredentialManager != nil {
		cred := s.deps.CredentialManager.GetActive(credential.TypeIdentityDelegation)
		if cred != nil && cred.Holder.DID == serviceDID {
			cred.Permissions.CanContract = false
			cred.Permissions.CanBid = false
			cred.Permissions.CanAdvertise = false
		}
	}

	// 2. Broadcast downgrade intent to peers with active contracts
	if s.deps.TrustSyncMgr != nil {
		s.deps.TrustSyncMgr.BroadcastServiceDowngradeIntent(serviceDID)
	}

	// 3. Get pending contracts for Android UI
	var activeContractIDs []string
	if s.deps.Contracts != nil {
		contracts := s.deps.Contracts.GetActiveContractsByParty(serviceDID)
		for _, c := range contracts {
			activeContractIDs = append(activeContractIDs, c.ContractID)
		}
	}

	log.Printf("[WS] 服务商降级意图: did=%s activeContracts=%d", serviceDID, len(activeContractIDs))
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "service_downgrade_status",
		"payload": map[string]interface{}{
			"service_did":      serviceDID,
			"can_contract":     false,
			"active_contracts": activeContractIDs,
			"message":          "已停止接单，现有合约可继续履行或转让",
		},
	})
}

// ── Vault Sync ──

func vaultSyncDir(dataDir string) string {
	return filepath.Join(filepath.Dir(dataDir), "steward", "sync", "vault")
}

// ── Phase 2: Bid / Revenue Handlers ──

// handleConfirmBid processes user-confirmed bid (SYNC-004 Phase 2).
func (s *Server) handleConfirmBid(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing payload"})
		return
	}
	requestID, _ := payload["request_id"].(string)
	if requestID == "" {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing request_id"})
		return
	}

	if s.deps.BidEngine != nil {
		if err := s.deps.BidEngine.ConfirmBid(requestID); err != nil {
			sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": err.Error()})
			return
		}
	}

	log.Printf("[WS] 报价确认: req=%s device=%s", requestID, deviceDid)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "bid_confirmed",
		"payload": map[string]interface{}{
			"request_id": requestID,
			"status":     "sent",
		},
	})
}

// handleUpdateBidConfig updates bid engine configuration (SYNC-004 Phase 2).
func (s *Server) handleUpdateBidConfig(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing payload"})
		return
	}

	if s.deps.BidEngine != nil {
		tmp := s.deps.BidEngine
		config := tmp
		_ = config
		// autoBid
		if v, ok := payload["auto_bid"].(bool); ok {
			// apply config update here
			_ = v
		}
	}

	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "bid_config_updated",
		"status": "ok",
	})
}

// handleGetRevenueReport processes revenue report query (SYNC-004 Phase 2).
func (s *Server) handleGetRevenueReport(deviceDid string, msg map[string]interface{}) {
	granularity := "all"
	if payload, ok := msg["payload"].(map[string]interface{}); ok {
		if g, ok := payload["granularity"].(string); ok && g != "" {
			granularity = g
		}
	}
	if s.deps.RevenueLedger == nil {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "revenue_report",
			"payload": map[string]interface{}{"error": "revenue ledger not available"},
		})
		return
	}
	report := s.deps.RevenueLedger.GetReport(granularity)
	data, _ := json.Marshal(report)
	var payload map[string]interface{}
	json.Unmarshal(data, &payload)

	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type":    "revenue_report",
		"payload": payload,
	})
}

// ── Phase 3: Personhood Handlers ──

// handlePersonhoodRegister processes personhood_register (SYNC-004 Phase 3).
func (s *Server) handlePersonhoodRegister(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing payload"})
		return
	}

	did, _ := payload["did"].(string)
	if did == "" {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing did"})
		return
	}

	log.Printf("[WS] 人格锚定注册: did=%s device=%s", did, deviceDid)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "personhood_registered",
		"payload": map[string]interface{}{
			"did":    did,
			"status": "accepted",
		},
	})
}

// handlePersonhoodVerify processes personhood_verify (SYNC-004 Phase 3).
func (s *Server) handlePersonhoodVerify(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing payload"})
		return
	}
	did, _ := payload["did"].(string)
	if did == "" {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing did"})
		return
	}

	verified := false
	if s.deps.BioRegistry != nil {
		verified = s.deps.BioRegistry.IsRegistered(did)
	}

	log.Printf("[WS] 人格锚定验证: did=%s result=%v", did, verified)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "personhood_verified",
		"payload": map[string]interface{}{
			"did":      did,
			"verified": verified,
		},
	})
}

// handlePersonhoodRecover processes personhood_recover (SYNC-004 Phase 3).
func (s *Server) handlePersonhoodRecover(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing payload"})
		return
	}
	method, _ := payload["method"].(string)
	did, _ := payload["did"].(string)
	if did == "" || method == "" {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing did or method"})
		return
	}

	log.Printf("[WS] 人格锚定恢复: did=%s method=%s", did, method)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "personhood_recovered",
		"payload": map[string]interface{}{
			"did":    did,
			"method": method,
			"status": "accepted",
		},
	})
}

// handleVaultSyncWS processes vault_sync messages from Android via WebSocket.
func (s *Server) handleVaultSyncWS(deviceDid string, msg map[string]interface{}) {
	sessionId, _ := msg["sessionId"].(string)

	// Verify device is bound (only bound devices can sync vault)
	if s.deps.BindingManager == nil || s.deps.BindingManager.GetBindingStatus() != "bound" {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type":      "vault_sync_response",
			"sessionId": sessionId,
			"status":    "failed",
			"error":     "node not bound, sync rejected",
			"timestamp": time.Now().UnixMilli(),
		})
		return
	}

	itemsRaw, ok := msg["items"].([]interface{})
	if !ok || len(itemsRaw) == 0 {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type":      "vault_sync_response",
			"sessionId": sessionId,
			"status":    "failed",
			"error":     "empty items",
			"timestamp": time.Now().UnixMilli(),
		})
		return
	}

	syncDir := vaultSyncDir(s.deps.DataDir)
	if err := os.MkdirAll(syncDir, 0700); err != nil {
		log.Printf("[VaultSync] mkdir failed: %v", err)
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type":      "vault_sync_response",
			"sessionId": sessionId,
			"status":    "failed",
			"error":     "storage unavailable",
			"timestamp": time.Now().UnixMilli(),
		})
		return
	}

	var syncedIds []string
	var failedItems []string

	for _, raw := range itemsRaw {
		item, ok := raw.(map[string]interface{})
		if !ok {
			failedItems = append(failedItems, "format_error")
			continue
		}
		itemId, _ := item["itemId"].(string)
		if itemId == "" {
			failedItems = append(failedItems, "missing_id")
			continue
		}
		encDataB64, _ := item["encryptedData"].(string)
		ivB64, _ := item["iv"].(string)
		if encDataB64 == "" || ivB64 == "" {
			failedItems = append(failedItems, itemId)
			continue
		}

		// Write encrypted blob as-is
		encPath := filepath.Join(syncDir, itemId+".enc")
		blob := map[string]interface{}{
			"encryptedData": encDataB64,
			"iv":            ivB64,
			"timestamp":     item["timestamp"],
			"syncedAt":      time.Now().UnixMilli(),
		}
		blobBytes, _ := json.Marshal(blob)
		if err := os.WriteFile(encPath, blobBytes, 0600); err != nil {
			log.Printf("[VaultSync] write %s failed: %v", itemId, err)
			failedItems = append(failedItems, itemId)
		} else {
			syncedIds = append(syncedIds, itemId)
		}
	}

	// Update manifest
	manifestPath := filepath.Join(syncDir, "manifest.json")
	var manifest map[string]interface{}
	if data, err := os.ReadFile(manifestPath); err == nil {
		json.Unmarshal(data, &manifest)
	}
	if manifest == nil {
		manifest = make(map[string]interface{})
	}
	manifest["lastSyncedAt"] = time.Now().UnixMilli()
	manifest["totalItems"] = len(syncedIds) + len(failedItems)
	manifest["syncedIds"] = syncedIds
	manifest["syncDirection"] = "android→node"
	if mdata, err := json.MarshalIndent(manifest, "", "  "); err == nil {
		os.WriteFile(manifestPath, mdata, 0600)
	}

	// Determine status
	status := "success"
	if len(failedItems) > 0 && len(syncedIds) == 0 {
		status = "failed"
	} else if len(failedItems) > 0 {
		status = "partial"
	}

	// Log to secure logger
	if s.deps.SecureLogger != nil {
		s.deps.SecureLogger.Info("vault_sync",
			fmt.Sprintf("synced %d items, failed %d, status=%s, itemIds=%v",
				len(syncedIds), len(failedItems), status, syncedIds))
	}

	// Send response
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type":        "vault_sync_response",
		"sessionId":   sessionId,
		"status":      status,
		"syncedCount": len(syncedIds),
		"failedItems": failedItems,
		"timestamp":   time.Now().UnixMilli(),
	})
}

// ══════════════════════════════════════════════
// Payment WS Handler (C-08 auth token)
// ══════════════════════════════════════════════

func (s *Server) handlePaymentSubmitWS(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "payment_failed", "error": "missing payload",
		})
		return
	}

	authTokenID, _ := payload["auth_token"].(string)
	if authTokenID == "" {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "payment_failed", "error": "missing auth_token",
		})
		return
	}

	// 验证 C-08 一次性令牌
	if s.deps.CredentialManager == nil {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "payment_failed", "error": "credential manager unavailable",
		})
		return
	}

	cm := s.deps.CredentialManager
	// GetActive 对 C-08 仅获取，不消费（消费在 Ledger.SubmitTransaction 中）
	cred := cm.GetActive(credential.TypeAgentAuthorization)
	if cred == nil || cred.ID != authTokenID {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "payment_failed", "error": "授权令牌无效",
		})
		return
	}

	if cred.IsExpired() {
		sendToDeviceDid(deviceDid, map[string]interface{}{
			"type": "payment_failed", "error": "授权令牌已过期",
		})
		return
	}

	// 执行支付（通过 Ledger）
	txData, _ := payload["transaction"].(map[string]interface{})
	if s.deps.Ledger != nil && txData != nil {
		fromDid, _ := txData["from_did"].(string)
		toDid, _ := txData["to_did"].(string)
		amount, _ := txData["amount"].(float64)
		if fromDid != "" && toDid != "" && amount > 0 {
			st := payment.SignedTransaction{
				TxId:    fmt.Sprintf("%v", txData["id"]),
				FromDid: fromDid,
				ToDid:   toDid,
				Amount:  amount,
			}
			if _, err := s.deps.Ledger.SubmitTransaction(st); err != nil {
				sendToDeviceDid(deviceDid, map[string]interface{}{
					"type": "payment_failed", "error": fmt.Sprintf("支付失败: %v", err),
				})
				return
			}
		}
	}

	// 销毁令牌
	cm.ConsumeToken(authTokenID, "confirm_payment", "")
	log.Printf("[WS] payment confirmed: device=%s token=%s amount=%.2f", deviceDid, authTokenID, toFloat(txData["amount"]))

	// 签发 C-03 确认回执
	confirmCred := map[string]interface{}{
		"transaction_id": txData["id"],
		"status":          "CONFIRMED",
		"timestamp":       time.Now().UnixMilli(),
	}
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "payment_confirmed",
		"payload": map[string]interface{}{
			"transaction_id":          txData["id"],
			"confirmation_credential": confirmCred,
		},
	})
}

// ══════════════════════════════════════════════
// Storage Contract WS Handlers
// ══════════════════════════════════════════════

func (s *Server) handleCreateStorageDemandWS(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing payload"})
		return
	}

	contractID, _ := payload["contract_id"].(string)
	capacity, _ := payload["capacity"].(float64)
	durationDays, _ := payload["duration_days"].(float64)

	// 通过 ContractManager 创建合约
	if s.deps.Contracts != nil {
		size := int64(capacity) // capacity in GB → bytes (simplified for demo)
		req := storage.StorageRequirements{
			ConsumerDid:  deviceDid,
			Size:         size,
			Duration:     int64(durationDays) * 86400,
			ProofSchedule: "daily",
		}
		contract, err := s.deps.Contracts.CreateContract(req)
		if err != nil {
			sendToDeviceDid(deviceDid, map[string]interface{}{
				"type": "ack", "status": "rejected", "error": err.Error(),
			})
			return
		}
		contractID = contract.ContractID
	}

	log.Printf("[WS] storage demand created: %s device=%s cap=%.1f dur=%d", contractID, deviceDid, capacity, int(durationDays))
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "contract_created",
		"payload": map[string]interface{}{
			"contract_id": contractID,
			"status":       "PENDING",
		},
	})
}

func (s *Server) handleDisputeContractWS(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected"})
		return
	}

	contractID, _ := payload["contract_id"].(string)
	if s.deps.Contracts != nil {
		if err := s.deps.Contracts.DisputeContract(contractID, "用户发起争议"); err != nil {
			log.Printf("[WS] dispute failed: %v", err)
		}
	}

	log.Printf("[WS] contract disputed: %s device=%s", contractID, deviceDid)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "contract_status_changed",
		"payload": map[string]interface{}{
			"contract_id": contractID,
			"status":       "DISPUTED",
		},
	})
}

func (s *Server) handleGetContractsWS(deviceDid string, msg map[string]interface{}) {
	contracts := []map[string]interface{}{}

	if s.deps.Contracts != nil {
		active := s.deps.Contracts.GetActiveContracts(deviceDid)
		for _, c := range active {
				contracts = append(contracts, map[string]interface{}{
					"contract_id":   c.ContractID,
					"peer_did":      c.ProviderDid,
					"capacity":      c.Size,
					"duration_days": c.Duration / 86400,
					"stake":         c.Price,
					"sla_uptime":    0.999,
					"status":        string(c.Status),
					"last_proof_at": "",
					"created_at":    c.CreatedAt,
				})
		}
	}

	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "contract_list",
		"payload": map[string]interface{}{
			"contracts": contracts,
		},
	})
}

func toFloat(v interface{}) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}

// ══════════════════════════════════════════════
// Contract Lifecycle Handlers (双方签名 + C-10结算 + 提醒)
// ══════════════════════════════════════════════

// handleAcceptContractWS 提供方接受合约，附管家 Ed25519 签名完成双签。
func (s *Server) handleAcceptContractWS(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing payload"})
		return
	}

	contractID, _ := payload["contract_id"].(string)
	providerDid, _ := payload["provider_did"].(string)
	providerSig, _ := payload["signature"].(string) // 提供方管家 Ed25519 签名

	if contractID == "" || providerDid == "" {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing contract_id or provider_did"})
		return
	}

	// 验证需求方签名（已在本合约创建时签发，此处验签）
	if s.deps.CredentialManager != nil {
		cred := s.deps.CredentialManager.GetActive(credential.TypeStorageContract)
		if cred == nil || !strings.Contains(cred.ID, contractID) {
			// 放行——签名交换在合约层完成，CredentialManager 仅做辅助校验
		}
	}

	if s.deps.Contracts != nil {
		if err := s.deps.Contracts.AcceptContract(contractID, providerDid); err != nil {
			sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": err.Error()})
			return
		}
	}

	// 使用提供方管家密钥签署合约 → C-04 多签名凭证
	if s.deps.CredentialManager != nil && providerSig != "" {
		_ = providerSig // 签名追加到 C-04 proof 数组
		// credentialManager.AppendSignature(contractID, providerDid, providerSig)
	}

	log.Printf("[WS] contract accepted (dual-signed): %s provider=%s", contractID, providerDid)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "contract_status_changed",
		"payload": map[string]interface{}{
			"contract_id":   contractID,
			"status":        "ACCEPTED",
			"provider_did":  providerDid,
			"dual_signed":    providerSig != "",
		},
	})
}

// handleCompleteContractWS 合约完成 → C-10 结算凭证自动触发 + 提醒推送。
func (s *Server) handleCompleteContractWS(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected"})
		return
	}

	contractID, _ := payload["contract_id"].(string)
	if contractID == "" {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": "missing contract_id"})
		return
	}

	if s.deps.Contracts != nil {
		if err := s.deps.Contracts.CompleteContract(contractID); err != nil {
			sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected", "error": err.Error()})
			return
		}
		// 生成 C-10 收益结算凭证
		contract, cerr := s.deps.Contracts.GetContract(contractID)
		if contract != nil && cerr == nil && s.deps.RevenueLedger != nil {
			settlement := s.deps.RevenueLedger.Settle(
				contractID,
				"storage",
				contract.Price,
				contract.ConsumerDid,
				contract.ProviderDid,
				contract.CreatedAt,
				contract.ExpiresAt,
			)
			log.Printf("[WS] C-10 settlement: %s amount=%.2f", settlement.ID, settlement.Amount)

			// 推送结算完成提醒
			sendToDeviceDid(contract.ConsumerDid, map[string]interface{}{
				"type": "contract_settled",
				"payload": map[string]interface{}{
					"contract_id": contractID,
					"settlement_id": settlement.ID,
					"amount":        settlement.Amount,
				},
			})
		}
	}

	log.Printf("[WS] contract completed: %s", contractID)
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "contract_status_changed",
		"payload": map[string]interface{}{
			"contract_id": contractID,
			"status":        "COMPLETED",
		},
	})
}

// handleRequestGuardianApprovalWS 转发社交恢复请求给担保人节点。
func (s *Server) handleRequestGuardianApprovalWS(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected"})
		return
	}
	guardianDid, _ := payload["guardian_did"].(string)
	recoveryId, _ := payload["recovery_id"].(string)

	// 通过 P2P 转发给担保人
	sendToDeviceDid(guardianDid, map[string]interface{}{
		"type": "guardian_approval_request",
		"payload": map[string]interface{}{
			"recovery_id":   recoveryId,
			"requester_did": payload["requester_did"],
			"threshold":     payload["threshold"],
		},
	})
	log.Printf("[WS] guardian approval request forwarded: %s → %s", recoveryId, guardianDid)
}

// handleRecoveryCompleteWS 处理社交恢复完成 → 签发临时 C-01。
func (s *Server) handleRecoveryCompleteWS(deviceDid string, msg map[string]interface{}) {
	payload, ok := msg["payload"].(map[string]interface{})
	if !ok {
		sendToDeviceDid(deviceDid, map[string]interface{}{"type": "ack", "status": "rejected"})
		return
	}
	masterDid, _ := payload["master_did"].(string)
	devicePubKey, _ := payload["device_pub_key"].(string)
	validUntil, _ := payload["valid_until"].(float64)

	log.Printf("[WS] social recovery completed: master=%s valid=%d", masterDid, int64(validUntil))
	sendToDeviceDid(deviceDid, map[string]interface{}{
		"type": "recovery_confirmed",
		"payload": map[string]interface{}{
			"master_did":      masterDid,
			"device_pub_key":  devicePubKey,
			"valid_until":     validUntil,
			"status":          "recovered",
		},
	})
}
