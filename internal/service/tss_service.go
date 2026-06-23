package service

import "github.com/sovexis/node/internal/tss"

// TSSService TSS 阈值签名业务服务
type TSSService struct {
	signer *tss.Signer
}

// NewTSSService 创建 TSS 服务实例
func NewTSSService(signer *tss.Signer) *TSSService {
	return &TSSService{signer: signer}
}

// InitiateKeygen 发起 TSS 密钥生成会话
func (s *TSSService) InitiateKeygen(sessionID string, partyCount int) (string, error) {
	return s.signer.InitiateKeygen(sessionID, partyCount)
}

// Sign 执行 TSS 协同签名
func (s *TSSService) Sign(sessionID string, message []byte) ([]byte, error) {
	return s.signer.Sign(sessionID, message)
}
