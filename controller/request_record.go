package controller

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service/requestrecord"
	"github.com/gin-gonic/gin"
)

// GetRequestRecordStatus 返回请求记录的运行状态（仅 root）。
func GetRequestRecordStatus(c *gin.Context) {
	common.ApiSuccess(c, requestrecord.GetStatus())
}

// GetRequestRecord 按 request_id 返回一条记录（仅 root）。
// download=1 时作为附件返回原始 JSON，便于保存或转发给他人。
func GetRequestRecord(c *gin.Context) {
	requestID := strings.TrimSpace(c.Query("request_id"))
	if requestID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "request_id is required"})
		return
	}
	if !requestrecord.ValidRequestID(requestID) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request_id"})
		return
	}
	data, err := requestrecord.Read(requestID)
	if err != nil {
		if errors.Is(err, requestrecord.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "request record not found: it may not have been recorded, has expired, or was cleaned up"})
			return
		}
		common.SysError("read request record failed: " + err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to read request record"})
		return
	}
	// 记录里是客户的完整请求内容，每次查看都留审计。
	recordManageAudit(c, "request_record.view", map[string]interface{}{"request_id": requestID})
	// 记录可能含客户 prompt，禁止任何中间层缓存。
	c.Header("Cache-Control", "no-store")
	if c.Query("download") == "1" {
		c.Header("Content-Disposition", `attachment; filename="`+requestID+`.json"`)
		c.Data(http.StatusOK, "application/json; charset=utf-8", data)
		return
	}
	// 记录在写入时已由 common.Marshal 生成，这里直接拼进统一的响应外壳，避免再解析、再压缩一遍。
	envelope := make([]byte, 0, len(data)+48)
	envelope = append(envelope, `{"success":true,"message":"","data":`...)
	envelope = append(envelope, data...)
	envelope = append(envelope, '}')
	c.Data(http.StatusOK, "application/json; charset=utf-8", envelope)
}

// ClearRequestRecords 清空全部请求记录（仅 root）。
func ClearRequestRecords(c *gin.Context) {
	removed, err := requestrecord.ClearAll()
	if err != nil {
		common.SysError("clear request records failed: " + err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to clear request records"})
		return
	}
	recordManageAudit(c, "request_record.clear", map[string]interface{}{"removed_bytes": removed})
	common.ApiSuccess(c, gin.H{"removed_bytes": removed})
}
