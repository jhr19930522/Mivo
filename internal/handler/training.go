package handler

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// TrainingHandler exposes Wave 2.6 Citation Correction and Wave 2.7/2.10 System
// Admin training, Golden Dataset, export/import, gatekeeper evaluation, and
// reranker hot-reload endpoints (ADR-0007, ADR-0008).
type TrainingHandler struct {
	svc *regulation.TrainingService
}

// NewTrainingHandler constructs a TrainingHandler.
func NewTrainingHandler(svc *regulation.TrainingService) *TrainingHandler {
	return &TrainingHandler{svc: svc}
}

type updateTrainingSampleStateRequest struct {
	State types.TrainingSampleState `json:"state" binding:"required"`
}

// CreateCitationCorrection godoc
// @Summary      提交引用纠偏
// @Description  标记回答中的错误条款引用，并可选绑定正确条款；需要目标空间 Editor 或 Space Admin 权限，若绑定正确条款则还需其所属空间 Viewer+ 权限，并自动生成一条 active 训练样本。
// @Tags         Regulatory Training
// @Accept       json
// @Produce      json
// @Param        request  body      regulation.CreateCitationCorrectionRequest  true  "引用纠偏请求"
// @Success      201      {object}  map[string]interface{}                      "创建成功的引用纠偏与训练样本 ID"
// @Failure      400      {object}  apperrors.AppError                             "参数无效"
// @Failure      403      {object}  apperrors.AppError                             "无权操作"
// @Failure      404      {object}  apperrors.AppError                             "文档或条款不存在"
// @Security     Bearer
// @Router       /citation-corrections [post]
func (h *TrainingHandler) CreateCitationCorrection(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	var req regulation.CreateCitationCorrectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid citation correction payload").WithDetails(err.Error()))
		return
	}
	res, err := h.svc.CreateCitationCorrection(c.Request.Context(), &req)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data":    res,
	})
}

// GetTrainingConfig godoc
// @Summary      获取重排训练与模型总览配置
// @Description  返回全局教师模型 ID、当前重排服务 active/candidate 版本与语料/黄金集统计（仅系统管理员）。
// @Tags         Regulatory Training
// @Produce      json
// @Success      200  {object}  map[string]interface{}  "训练配置与统计"
// @Failure      403  {object}  apperrors.AppError         "需要系统管理员权限"
// @Security     Bearer
// @Router       /training/config [get]
func (h *TrainingHandler) GetTrainingConfig(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	cfg, err := h.svc.GetConfig(c.Request.Context())
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    cfg,
	})
}

// UpdateTrainingConfig godoc
// @Summary      更新全局教师模型配置
// @Description  更新全局教师模型 ID（regulation.teacher_model_id），仅系统管理员可操作。
// @Tags         Regulatory Training
// @Accept       json
// @Produce      json
// @Param        request  body      regulation.UpdateTrainingConfigRequest  true  "教师模型配置"
// @Success      200      {object}  map[string]interface{}                  "更新后的训练配置"
// @Failure      400      {object}  apperrors.AppError                         "参数无效"
// @Failure      403      {object}  apperrors.AppError                         "需要系统管理员权限"
// @Security     Bearer
// @Router       /training/config [put]
func (h *TrainingHandler) UpdateTrainingConfig(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	var req regulation.UpdateTrainingConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid training config payload").WithDetails(err.Error()))
		return
	}
	cfg, err := h.svc.UpdateConfig(c.Request.Context(), &req)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    cfg,
	})
}

// TriggerSynthesize godoc
// @Summary      触发教师模型合成造数
// @Description  按指定文档、空间或全公司所有开启制度模式的空间入队 regulation:synthesize 任务，生成一线口语化问法与难负例挖掘任务（仅系统管理员）。
// @Tags         Regulatory Training
// @Accept       json
// @Produce      json
// @Param        request  body      regulation.TriggerSynthesizeRequest  false  "合成范围参数"
// @Success      200      {object}  map[string]interface{}               "入队条款数"
// @Failure      400      {object}  apperrors.AppError                      "参数无效或未配置教师模型"
// @Failure      403      {object}  apperrors.AppError                      "需要系统管理员权限"
// @Security     Bearer
// @Router       /training/synthesize [post]
func (h *TrainingHandler) TriggerSynthesize(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	var req regulation.TriggerSynthesizeRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		_ = c.Error(apperrors.NewBadRequestError("invalid synthesize payload").WithDetails(err.Error()))
		return
	}
	res, err := h.svc.TriggerSynthesize(c.Request.Context(), &req)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    res,
	})
}

// ListTrainingSamples godoc
// @Summary      查询训练样本列表
// @Description  分页列出重排训练语料，支持按 origin（synthetic/correction）和 state（active/rejected）过滤（仅系统管理员）。
// @Tags         Regulatory Training
// @Produce      json
// @Param        origin     query     string  false  "样本来源: synthetic | correction"
// @Param        state      query     string  false  "样本状态: active | rejected"
// @Param        page       query     int     false  "页码（默认 1）"
// @Param        page_size  query     int     false  "每页数量（默认 20，最大 200）"
// @Success      200        {object}  map[string]interface{}  "训练样本列表及总数"
// @Failure      400        {object}  apperrors.AppError         "过滤参数无效"
// @Failure      403        {object}  apperrors.AppError         "需要系统管理员权限"
// @Security     Bearer
// @Router       /training/samples [get]
func (h *TrainingHandler) ListTrainingSamples(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	origin := types.TrainingSampleOrigin(strings.TrimSpace(c.Query("origin")))
	state := types.TrainingSampleState(strings.TrimSpace(c.Query("state")))
	page, err := parsePositiveIntQuery(c.Query("page"), 1)
	if err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid page query parameter"))
		return
	}
	pageSize, err := parsePositiveIntQuery(c.Query("page_size"), 20)
	if err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid page_size query parameter"))
		return
	}

	samples, total, err := h.svc.ListSamples(c.Request.Context(), origin, state, page, pageSize)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    samples,
		"total":   total,
	})
}

// UpdateTrainingSampleState godoc
// @Summary      更新训练样本状态
// @Description  在 active 与 rejected 之间切换训练样本状态，控制是否参与训练包导出（仅系统管理员）。
// @Tags         Regulatory Training
// @Accept       json
// @Produce      json
// @Param        id       path      string                           true  "训练样本 ID"
// @Param        request  body      updateTrainingSampleStateRequest true  "目标状态"
// @Success      200      {object}  map[string]interface{}           "更新后的训练样本"
// @Failure      400      {object}  apperrors.AppError                  "参数无效"
// @Failure      403      {object}  apperrors.AppError                  "需要系统管理员权限"
// @Failure      404      {object}  apperrors.AppError                  "样本不存在"
// @Security     Bearer
// @Router       /training/samples/{id} [patch]
func (h *TrainingHandler) UpdateTrainingSampleState(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	var req updateTrainingSampleStateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid sample state payload").WithDetails(err.Error()))
		return
	}
	updated, err := h.svc.UpdateSampleState(c.Request.Context(), id, req.State)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    updated,
	})
}

// ListGoldenItems godoc
// @Summary      获取本地黄金集条目列表
// @Description  列出本地门禁评测专用黄金集条目（永不导出至云端训练），支持按 trap_only 过滤（仅系统管理员）。
// @Tags         Regulatory Training
// @Produce      json
// @Param        trap_only  query     bool  false  "是否仅列出陷阱题"
// @Success      200        {object}  map[string]interface{}  "黄金集条目列表"
// @Failure      400        {object}  apperrors.AppError         "参数无效"
// @Failure      403        {object}  apperrors.AppError         "需要系统管理员权限"
// @Security     Bearer
// @Router       /training/golden-items [get]
func (h *TrainingHandler) ListGoldenItems(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	trapOnly := false
	if raw := strings.TrimSpace(c.Query("trap_only")); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			_ = c.Error(apperrors.NewBadRequestError("invalid trap_only query parameter"))
			return
		}
		trapOnly = parsed
	}
	items, err := h.svc.ListGoldenItems(c.Request.Context(), trapOnly)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}

// CreateGoldenItem godoc
// @Summary      创建黄金集条目
// @Description  新增一条用于本地门禁评测的黄金集条目（仅系统管理员）。
// @Tags         Regulatory Training
// @Accept       json
// @Produce      json
// @Param        request  body      regulation.GoldenItemInput  true  "黄金集条目"
// @Success      201      {object}  map[string]interface{}      "创建成功的黄金集条目"
// @Failure      400      {object}  apperrors.AppError             "参数无效"
// @Failure      403      {object}  apperrors.AppError             "需要系统管理员权限"
// @Security     Bearer
// @Router       /training/golden-items [post]
func (h *TrainingHandler) CreateGoldenItem(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	var req regulation.GoldenItemInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid golden item payload").WithDetails(err.Error()))
		return
	}
	item, err := h.svc.CreateGoldenItem(c.Request.Context(), &req)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data":    item,
	})
}

// UpdateGoldenItem godoc
// @Summary      更新黄金集条目
// @Description  修改黄金集条目的问法、期望条款、混淆干扰项或陷阱标记（仅系统管理员）。
// @Tags         Regulatory Training
// @Accept       json
// @Produce      json
// @Param        id       path      string                      true  "黄金集条目 ID"
// @Param        request  body      regulation.GoldenItemInput  true  "黄金集更新内容"
// @Success      200      {object}  map[string]interface{}      "更新后的黄金集条目"
// @Failure      400      {object}  apperrors.AppError             "参数无效"
// @Failure      403      {object}  apperrors.AppError             "需要系统管理员权限"
// @Failure      404      {object}  apperrors.AppError             "条目不存在"
// @Security     Bearer
// @Router       /training/golden-items/{id} [put]
func (h *TrainingHandler) UpdateGoldenItem(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	var req regulation.GoldenItemInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid golden item payload").WithDetails(err.Error()))
		return
	}
	item, err := h.svc.UpdateGoldenItem(c.Request.Context(), id, &req)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    item,
	})
}

// DeleteGoldenItem godoc
// @Summary      删除黄金集条目
// @Description  软删除一条黄金集条目（仅系统管理员）。
// @Tags         Regulatory Training
// @Produce      json
// @Param        id   path      string                  true  "黄金集条目 ID"
// @Success      200  {object}  map[string]interface{}  "删除结果"
// @Failure      403  {object}  apperrors.AppError         "需要系统管理员权限"
// @Failure      404  {object}  apperrors.AppError         "条目不存在"
// @Security     Bearer
// @Router       /training/golden-items/{id} [delete]
func (h *TrainingHandler) DeleteGoldenItem(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if err := h.svc.DeleteGoldenItem(c.Request.Context(), id); err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
	})
}

// ListTrainingExports godoc
// @Summary      获取训练包导出历史
// @Description  列出历史导出的云端微调训练包记录（仅系统管理员）。
// @Tags         Regulatory Training
// @Produce      json
// @Success      200  {object}  map[string]interface{}  "训练包导出列表"
// @Failure      403  {object}  apperrors.AppError         "需要系统管理员权限"
// @Security     Bearer
// @Router       /training/exports [get]
func (h *TrainingHandler) ListTrainingExports(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	exports, err := h.svc.ListExports(c.Request.Context(), 100)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    exports,
	})
}

// CreateTrainingExport godoc
// @Summary      导出云端微调训练包（Zip）
// @Description  仅打包 active 状态的 training_samples（永不包含黄金集），产出符合 trainer/dataset.py 契约的 samples.jsonl 与 manifest.json 压缩包（仅系统管理员）。
// @Tags         Regulatory Training
// @Accept       json
// @Produce      json
// @Success      201  {object}  map[string]interface{}  "新建的导出记录"
// @Failure      403  {object}  apperrors.AppError         "需要系统管理员权限"
// @Security     Bearer
// @Router       /training/exports [post]
func (h *TrainingHandler) CreateTrainingExport(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	exp, err := h.svc.CreateExport(c.Request.Context())
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data":    exp,
	})
}

// DownloadTrainingExport godoc
// @Summary      下载训练包 Zip 文件
// @Description  下载指定训练导出记录对应的二进制 zip 归档文件（仅系统管理员）。
// @Tags         Regulatory Training
// @Produce      application/zip
// @Param        id   path      string  true  "训练导出 ID"
// @Success      200  {file}    binary  "训练包 zip 文件"
// @Failure      403  {object}  apperrors.AppError  "需要系统管理员权限"
// @Failure      404  {object}  apperrors.AppError  "导出文件不存在"
// @Security     Bearer
// @Router       /training/exports/{id}/download [get]
func (h *TrainingHandler) DownloadTrainingExport(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	exp, archivePath, err := h.svc.ResolveExportArchive(c.Request.Context(), id)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	filename := fmt.Sprintf("training-export-%s.zip", exp.ID)
	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	c.Header("X-Content-Type-Options", "nosniff")
	c.File(archivePath)
}

// ListModelVersions godoc
// @Summary      获取重排模型版本列表
// @Description  列出所有已导入、评测中、已拒绝、在线及已退役的重排模型版本（仅系统管理员）。
// @Tags         Regulatory Training
// @Produce      json
// @Success      200  {object}  map[string]interface{}  "模型版本列表"
// @Failure      403  {object}  apperrors.AppError         "需要系统管理员权限"
// @Security     Bearer
// @Router       /training/models [get]
func (h *TrainingHandler) ListModelVersions(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	versions, err := h.svc.ListModelVersions(c.Request.Context())
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    versions,
	})
}

// ImportModelVersion godoc
// @Summary      导入微调重排模型权重包
// @Description  接收 multipart/form-data（file=weights.tar.gz, version, sha256, export_id），校验版本名与 SHA-256 并安全解压至重排模型目录（仅系统管理员）。
// @Tags         Regulatory Training
// @Accept       multipart/form-data
// @Produce      json
// @Param        file       formData  file    true   "weights.tar.gz 压缩包"
// @Param        version    formData  string  true   "模型版本标识（^[a-zA-Z0-9._-]+$）"
// @Param        sha256     formData  string  false  "可选 64 位十六进制 SHA-256 校验值"
// @Param        export_id  formData  string  false  "可选关联的训练导出 ID"
// @Success      201        {object}  map[string]interface{}  "导入的模型版本记录"
// @Failure      400        {object}  apperrors.AppError         "归档或校验无效"
// @Failure      403        {object}  apperrors.AppError         "需要系统管理员权限"
// @Failure      409        {object}  apperrors.AppError         "版本号已存在"
// @Security     Bearer
// @Router       /training/models [post]
func (h *TrainingHandler) ImportModelVersion(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	version := strings.TrimSpace(c.PostForm("version"))
	sha256Sum := strings.TrimSpace(c.PostForm("sha256"))
	exportID := strings.TrimSpace(c.PostForm("export_id"))

	fileHeader, err := c.FormFile("file")
	if err != nil {
		_ = c.Error(apperrors.NewBadRequestError("file form field (weights.tar.gz) is required").WithDetails(err.Error()))
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		_ = c.Error(apperrors.NewBadRequestError("failed to open uploaded weights file").WithDetails(err.Error()))
		return
	}
	defer f.Close()

	mv, err := h.svc.ImportModelVersion(c.Request.Context(), version, sha256Sum, exportID, f)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data":    mv,
	})
}

// EvaluateModelVersion godoc
// @Summary      执行本地黄金集门禁评测
// @Description  将目标版本加载至 mivo-reranker candidate 槽位，逐条对比 active 与 candidate 的 MRR@10、Recall@5 与陷阱题零退化门禁（仅系统管理员）。
// @Tags         Regulatory Training
// @Produce      json
// @Param        id   path      string                  true  "模型版本 ID"
// @Success      200  {object}  map[string]interface{}  "包含 eval_report 的模型版本"
// @Failure      400  {object}  apperrors.AppError         "黄金集为空或加载失败"
// @Failure      403  {object}  apperrors.AppError         "需要系统管理员权限"
// @Failure      404  {object}  apperrors.AppError         "模型版本不存在"
// @Security     Bearer
// @Router       /training/models/{id}/evaluate [post]
func (h *TrainingHandler) EvaluateModelVersion(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	mv, err := h.svc.EvaluateModelVersion(c.Request.Context(), id)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    mv,
	})
}

// ActivateModelVersion godoc
// @Summary      热切换上线候选重排模型
// @Description  要求目标版本已通过黄金集门禁评测（eval_report.gate_passed=true），原子提升 candidate -> active 并退役旧版本（仅系统管理员）。
// @Tags         Regulatory Training
// @Produce      json
// @Param        id   path      string                  true  "模型版本 ID"
// @Success      200  {object}  map[string]interface{}  "已上线的模型版本"
// @Failure      400  {object}  apperrors.AppError         "未通过门禁评测"
// @Failure      403  {object}  apperrors.AppError         "需要系统管理员权限"
// @Failure      404  {object}  apperrors.AppError         "模型版本不存在"
// @Security     Bearer
// @Router       /training/models/{id}/activate [post]
func (h *TrainingHandler) ActivateModelVersion(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	mv, err := h.svc.ActivateModelVersion(c.Request.Context(), id)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    mv,
	})
}

// RollbackModelVersion godoc
// @Summary      一键回滚至历史重排模型版本
// @Description  调用 mivo-reranker /reload 切回指定已退役或已通过门禁的版本并更新在线状态（仅系统管理员）。
// @Tags         Regulatory Training
// @Produce      json
// @Param        id   path      string                  true  "模型版本 ID"
// @Success      200  {object}  map[string]interface{}  "回滚后生效的模型版本"
// @Failure      400  {object}  apperrors.AppError         "目标版本不可回滚"
// @Failure      403  {object}  apperrors.AppError         "需要系统管理员权限"
// @Failure      404  {object}  apperrors.AppError         "模型版本不存在"
// @Security     Bearer
// @Router       /training/models/{id}/rollback [post]
func (h *TrainingHandler) RollbackModelVersion(c *gin.Context) {
	if h.svc == nil {
		_ = c.Error(apperrors.NewInternalServerError("training service is not configured"))
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	mv, err := h.svc.RollbackModelVersion(c.Request.Context(), id)
	if err != nil {
		writeTrainingHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    mv,
	})
}

func parsePositiveIntQuery(raw string, def int) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return def, nil
	}
	v, err := strconv.Atoi(trimmed)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("must be a positive integer")
	}
	return v, nil
}

func writeTrainingHandlerError(c *gin.Context, err error) {
	if appErr, ok := apperrors.IsAppError(err); ok {
		_ = c.Error(appErr)
		return
	}
	_ = c.Error(apperrors.NewInternalServerError(err.Error()))
}
