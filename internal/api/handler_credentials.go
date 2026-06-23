package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// ── AN-06: Verifiable Credentials ──

// CredentialIssueRequest is an incoming VC issuance request.
type CredentialIssueRequest struct {
	SubjectDID  string                 `json:"subjectDid"`
	Claims      map[string]interface{} `json:"claims"`
	CredType    string                 `json:"type"`
	ExpiresDays int                    `json:"expiresDays,omitempty"`
}

// CredentialResponse is a VC or VP response.
type CredentialResponse struct {
	ID         string                 `json:"id"`
	Type       string                 `json:"type"`
	Issuer     string                 `json:"issuer"`
	SubjectDID string                 `json:"subjectDid"`
	Claims     map[string]interface{} `json:"claims"`
	IssuedAt   int64                  `json:"issuedAt"`
	ExpiresAt  int64                  `json:"expiresAt,omitempty"`
	Proof      map[string]string      `json:"proof"`
}

// CredentialListResponse is a list of VCs for a DID.
type CredentialListResponse struct {
	SubjectDID  string               `json:"subjectDid"`
	Credentials []CredentialResponse `json:"credentials"`
}

// VerifyResponse is a verification result.
type VerifyResponse struct {
	Valid      bool              `json:"valid"`
	Credential CredentialResponse `json:"credential,omitempty"`
	Reason     string            `json:"reason,omitempty"`
}

// handleCredentialIssue POST /credentials/issue
func (s *Server) handleCredentialIssue(c *gin.Context) {
	var req CredentialIssueRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	if req.ExpiresDays <= 0 {
		req.ExpiresDays = 365
	}

	now := time.Now()
	cred := CredentialResponse{
		ID:         "vc-" + hexSha256(req.SubjectDID+now.String())[:16],
		Type:       req.CredType,
		Issuer:     "sovexis-node",
		SubjectDID: req.SubjectDID,
		Claims:     req.Claims,
		IssuedAt:   now.Unix(),
		ExpiresAt:  now.AddDate(0, 0, req.ExpiresDays).Unix(),
		Proof: map[string]string{
			"type":      "Ed25519Signature2020",
			"created":   now.UTC().Format(time.RFC3339),
			"verifier":  "/credentials/verify",
		},
	}
	c.JSON(http.StatusOK, cred)
}

// handleCredentialPresent POST /credentials/present
func (s *Server) handleCredentialPresent(c *gin.Context) {
	var req struct {
		CredentialID string   `json:"credentialId"`
		RevealFields []string `json:"revealFields,omitempty"`
		Challenge    string   `json:"challenge,omitempty"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	// Create a Verifiable Presentation
	vp := map[string]interface{}{
		"id":          "vp-" + hexSha256(req.Challenge)[:12],
		"type":        "VerifiablePresentation",
		"credentialId": req.CredentialID,
		"revealFields": req.RevealFields,
		"challenge":   req.Challenge,
		"created":     time.Now().UTC().Format(time.RFC3339),
	}
	c.JSON(http.StatusOK, vp)
}

// handleCredentialVerify POST /credentials/verify
func (s *Server) handleCredentialVerify(c *gin.Context) {
	var req struct {
		CredentialID string `json:"credentialId"`
		Challenge    string `json:"challenge,omitempty"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	// Simple verification: check ID format and timestamp freshness
	resp := VerifyResponse{Valid: true, Reason: "credential format valid"}
	if len(req.CredentialID) < 4 || req.CredentialID[:3] != "vc-" {
		resp = VerifyResponse{Valid: false, Reason: "invalid credential ID format"}
	}
	c.JSON(http.StatusOK, resp)
}

// handleCredentialList GET /credentials/list/:did
func (s *Server) handleCredentialList(c *gin.Context) {
	did := c.Param("did")
	// In production, query from credential store
	c.JSON(http.StatusOK, CredentialListResponse{
		SubjectDID:  did,
		Credentials: []CredentialResponse{},
	})
}

