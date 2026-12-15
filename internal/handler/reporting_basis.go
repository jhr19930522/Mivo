package handler

import (
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/basis"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	basisQueryDateLayout       = "2006-01-02"
	maxBasisImportUploadBytes  = 50 << 20 // 50 MiB
	basisExportStyleEastWide   = "east_wide"
	basisExcelContentType      = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	basisExportFallbackASCIIFn = "reporting-basis-wide.xlsx"
)

// CreateBasisDraftRequest is the optional JSON body for POST .../basis/tables/:tableId/drafts.
type CreateBasisDraftRequest struct {
	SourceBankBasisID string `json:"source_bank_basis_id,omitempty"`
}

// PublishBasisDraftRequest is the JSON body for POST .../basis/drafts/:bbId/publish.
type PublishBasisDraftRequest struct {
	EffectiveFrom string `json:"effective_from" binding:"required"`
	ChangeNote    string `json:"change_note"`
}

// UpsertBasisSegmentRequest is the JSON body for PUT .../basis/drafts/:bbId/segments[/:segId].
type UpsertBasisSegmentRequest struct {
	ID              string `json:"id,omitempty"`
	Seq             int    `json:"seq"`
	Name            string `json:"name" binding:"required"`
	SourceSystems   string `json:"source_systems,omitempty"`
	SourceScreens   string `json:"source_screens,omitempty"`
	CollectionScope string `json:"collection_scope,omitempty"`
	Filters         string `json:"filters,omitempty"`
	BusinessRules   string `json:"business_rules,omitempty"`
	Remarks         string `json:"remarks,omitempty"`
	TechMainTable   string `json:"tech_main_table,omitempty"`
	TechJoins       string `json:"tech_joins,omitempty"`
	TechConditions  string `json:"tech_conditions,omitempty"`
}

// UpsertItemMappingRequest is the JSON body for PUT .../basis/drafts/:bbId/mappings[/:mapId].
type UpsertItemMappingRequest struct {
	ID               string                   `json:"id,omitempty"`
	SegmentID        string                   `json:"segment_id" binding:"required"`
	ReportingItemID  string                   `json:"reporting_item_id" binding:"required"`
	SourceSystem     string                   `json:"source_system,omitempty"`
	Screen           string                   `json:"screen,omitempty"`
	ScreenField      string                   `json:"screen_field,omitempty"`
	BusinessRule     string                   `json:"business_rule,omitempty"`
	Remarks          string                   `json:"remarks,omitempty"`
	MappingMethod    *types.MappingMethod     `json:"mapping_method,omitempty"`
	Expression       string                   `json:"expression,omitempty"`
	SourceFields     types.SourceFieldRefList `json:"source_fields,omitempty"`
	Measure          string                   `json:"measure,omitempty"`
	DimensionFilter  string                   `json:"dimension_filter,omitempty"`
	Satisfaction     *types.BasisSatisfaction `json:"satisfaction,omitempty"`
	SatisfactionNote string                   `json:"satisfaction_note,omitempty"`
	OpenQuestion     string                   `json:"open_question,omitempty"`
}

// ReportingBasisHandler exposes JWT-only REST endpoints under
// /api/v1/knowledge-bases/:id/basis/* for querying, authoring drafts,
// publishing versions, importing spreadsheets, and exporting anonymized wide Excel.
type ReportingBasisHandler struct {
	kbService      interfaces.KnowledgeBaseService
	kbShareService interfaces.KBShareService
	spaceRoles     interfaces.SpaceMemberService
	basisService   interfaces.ReportingBasisService
	importService  interfaces.BasisImportService
}

// NewReportingBasisHandler constructs a ReportingBasisHandler.
func NewReportingBasisHandler(
	kbService interfaces.KnowledgeBaseService,
	kbShareService interfaces.KBShareService,
	spaceRoles interfaces.SpaceMemberService,
	basisService interfaces.ReportingBasisService,
	importService interfaces.BasisImportService,
) *ReportingBasisHandler {
	return &ReportingBasisHandler{
		kbService:      kbService,
		kbShareService: kbShareService,
		spaceRoles:     spaceRoles,
		basisService:   basisService,
		importService:  importService,
	}
}

// GetTree godoc
// @Summary      获取口径库体系树
// @Description  获取空间内的报送体系版本与报送表树，银行口径空间附带各表银行口径发布与草稿状态（Viewer 及以上可读）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id   path      string  true  "空间ID"
// @Success      200  {object}  map[string]interface{}  "体系与报送表树"
// @Failure      400  {object}  errors.AppError         "请求参数错误"
// @Failure      403  {object}  errors.AppError         "无权限访问"
// @Failure      404  {object}  errors.AppError         "空间不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/tree [get]
func (h *ReportingBasisHandler) GetTree(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleViewer)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.basisService == nil {
		_ = c.Error(errors.NewInternalServerError("reporting basis service is not configured"))
		return
	}
	tree, err := h.basisService.GetTree(c.Request.Context(), kb.TenantID, kb.ID)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    tree,
	})
}

// GetTableMatrix godoc
// @Summary      获取报送表口径矩阵
// @Description  获取指定报送表的报送项 × 口径段矩阵、字段映射、跨体系对应与内嵌监管口径（对标准口径空间无读权限时仅返回报送项编码与名称）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id       path      string  true   "空间ID"
// @Param        tableId  path      string  true   "报送表ID"
// @Param        period   query     string  false  "报送期（YYYY-MM-DD），不传取当前生效版本"
// @Param        version  query     int     false  "指定银行口径版本号（可查看历史或草稿版本）"
// @Success      200      {object}  map[string]interface{}  "报送表口径矩阵"
// @Failure      400      {object}  errors.AppError         "请求参数错误"
// @Failure      403      {object}  errors.AppError         "无权限访问"
// @Failure      404      {object}  errors.AppError         "空间或报送表不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/tables/{tableId} [get]
func (h *ReportingBasisHandler) GetTableMatrix(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleViewer)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.basisService == nil {
		_ = c.Error(errors.NewInternalServerError("reporting basis service is not configured"))
		return
	}
	tableID := strings.TrimSpace(c.Param("tableId"))
	if tableID == "" {
		_ = c.Error(errors.NewBadRequestError("table_id is required"))
		return
	}
	period, err := parseOptionalBasisDate(c.Query("period"), "period")
	if err != nil {
		_ = c.Error(err)
		return
	}
	versionNo, err := parseOptionalPositiveInt(c.Query("version"), "version")
	if err != nil {
		_ = c.Error(err)
		return
	}

	ctx := c.Request.Context()
	tbl, err := h.basisService.GetTable(ctx, tableID)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	canReadStandard := tbl.KnowledgeBaseID == kb.ID || h.canCallerReadSpace(c, tbl.KnowledgeBaseID)

	matrix, err := h.basisService.GetTableMatrix(ctx, kb.TenantID, kb.ID, tableID, period, versionNo, canReadStandard)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    matrix,
	})
}

// ListTableVersions godoc
// @Summary      获取银行口径版本列表
// @Description  获取指定报送表在当前银行空间的所有银行口径版本与修订说明（按版本号降序）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id       path      string  true  "空间ID"
// @Param        tableId  path      string  true  "报送表ID"
// @Success      200      {object}  map[string]interface{}  "版本列表"
// @Failure      400      {object}  errors.AppError         "请求参数错误"
// @Failure      403      {object}  errors.AppError         "无权限访问"
// @Failure      404      {object}  errors.AppError         "空间不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/tables/{tableId}/versions [get]
func (h *ReportingBasisHandler) ListTableVersions(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleViewer)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.basisService == nil {
		_ = c.Error(errors.NewInternalServerError("reporting basis service is not configured"))
		return
	}
	tableID := strings.TrimSpace(c.Param("tableId"))
	if tableID == "" {
		_ = c.Error(errors.NewBadRequestError("table_id is required"))
		return
	}
	versions, err := h.basisService.ListTableVersions(c.Request.Context(), kb.ID, tableID)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    versions,
	})
}

// CreateDraft godoc
// @Summary      创建银行口径草稿
// @Description  为指定报送表创建新草稿（未传 source_bank_basis_id 时自动深拷贝最新已发布版本；每表至多存在一个草稿，Contributor 及以上可操作）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id       path      string                   true   "空间ID"
// @Param        tableId  path      string                   true   "报送表ID"
// @Param        request  body      CreateBasisDraftRequest  false  "草稿来源参数"
// @Success      201      {object}  map[string]interface{}   "新建草稿"
// @Failure      400      {object}  errors.AppError          "请求参数错误"
// @Failure      403      {object}  errors.AppError          "无权限操作"
// @Failure      404      {object}  errors.AppError          "空间或报送表不存在"
// @Failure      409      {object}  errors.AppError          "该报送表已存在草稿"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/tables/{tableId}/drafts [post]
func (h *ReportingBasisHandler) CreateDraft(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleContributor)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.basisService == nil {
		_ = c.Error(errors.NewInternalServerError("reporting basis service is not configured"))
		return
	}
	tableID := strings.TrimSpace(c.Param("tableId"))
	if tableID == "" {
		_ = c.Error(errors.NewBadRequestError("table_id is required"))
		return
	}

	var req CreateBasisDraftRequest
	if c.Request.Body != nil && c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil && !stderrors.Is(err, io.EOF) {
			_ = c.Error(errors.NewBadRequestError("invalid create draft payload").WithDetails(err.Error()))
			return
		}
	}

	userID, _ := types.UserIDFromContext(c.Request.Context())
	draft, err := h.basisService.CreateDraft(c.Request.Context(), kb.TenantID, kb.ID, tableID, req.SourceBankBasisID, userID)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data":    draft,
	})
}

// UpsertSegment godoc
// @Summary      创建或更新口径段
// @Description  在草稿态银行口径下新增或编辑口径段；已发布版本拒绝修改并返回 409（Contributor 及以上可操作）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id       path      string                     true   "空间ID"
// @Param        bbId     path      string                     true   "银行口径草稿ID"
// @Param        segId    path      string                     false  "口径段ID（更新时可传）"
// @Param        request  body      UpsertBasisSegmentRequest  true   "口径段内容"
// @Success      200      {object}  map[string]interface{}     "保存后的口径段"
// @Failure      400      {object}  errors.AppError            "请求参数错误"
// @Failure      403      {object}  errors.AppError            "无权限操作"
// @Failure      404      {object}  errors.AppError            "银行口径不存在"
// @Failure      409      {object}  errors.AppError            "已发布版本不可修改"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/drafts/{bbId}/segments [put]
// @Router       /knowledge-bases/{id}/basis/drafts/{bbId}/segments/{segId} [put]
func (h *ReportingBasisHandler) UpsertSegment(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleContributor)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.basisService == nil {
		_ = c.Error(errors.NewInternalServerError("reporting basis service is not configured"))
		return
	}
	bbID := strings.TrimSpace(c.Param("bbId"))
	if bbID == "" {
		_ = c.Error(errors.NewBadRequestError("bank_basis_id is required"))
		return
	}

	var req UpsertBasisSegmentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(errors.NewBadRequestError("invalid segment payload").WithDetails(err.Error()))
		return
	}
	segID := strings.TrimSpace(c.Param("segId"))
	if segID == "" {
		segID = strings.TrimSpace(req.ID)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		_ = c.Error(errors.NewBadRequestError("segment name is required"))
		return
	}

	seg := &types.BasisSegment{
		ID:              segID,
		TenantID:        kb.TenantID,
		KnowledgeBaseID: kb.ID,
		BankBasisID:     bbID,
		Seq:             req.Seq,
		Name:            name,
		SourceSystems:   req.SourceSystems,
		SourceScreens:   req.SourceScreens,
		CollectionScope: req.CollectionScope,
		Filters:         req.Filters,
		BusinessRules:   req.BusinessRules,
		Remarks:         req.Remarks,
		TechMainTable:   req.TechMainTable,
		TechJoins:       req.TechJoins,
		TechConditions:  req.TechConditions,
	}
	saved, err := h.basisService.UpsertSegment(c.Request.Context(), kb.TenantID, kb.ID, bbID, seg)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    saved,
	})
}

// DeleteSegment godoc
// @Summary      删除口径段
// @Description  删除草稿态银行口径下的口径段及其全部字段映射；已发布版本拒绝修改并返回 409（Contributor 及以上可操作）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id     path      string  true  "空间ID"
// @Param        bbId   path      string  true  "银行口径草稿ID"
// @Param        segId  path      string  true  "口径段ID"
// @Success      200    {object}  map[string]interface{}  "删除成功"
// @Failure      400    {object}  errors.AppError         "请求参数错误"
// @Failure      403    {object}  errors.AppError         "无权限操作"
// @Failure      404    {object}  errors.AppError         "银行口径或口径段不存在"
// @Failure      409    {object}  errors.AppError         "已发布版本不可修改"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/drafts/{bbId}/segments/{segId} [delete]
func (h *ReportingBasisHandler) DeleteSegment(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleContributor)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.basisService == nil {
		_ = c.Error(errors.NewInternalServerError("reporting basis service is not configured"))
		return
	}
	bbID := strings.TrimSpace(c.Param("bbId"))
	segID := strings.TrimSpace(c.Param("segId"))
	if bbID == "" || segID == "" {
		_ = c.Error(errors.NewBadRequestError("bank_basis_id and segment_id are required"))
		return
	}
	if err := h.basisService.DeleteSegment(c.Request.Context(), kb.ID, bbID, segID); err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
	})
}

// UpsertMapping godoc
// @Summary      创建或更新字段映射
// @Description  在草稿态银行口径下保存单个（口径段 × 报送项）单元格的业务面与技术面映射；已发布版本返回 409（Contributor 及以上可操作）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id       path      string                    true   "空间ID"
// @Param        bbId     path      string                    true   "银行口径草稿ID"
// @Param        mapId    path      string                    false  "映射ID（更新时可传）"
// @Param        request  body      UpsertItemMappingRequest  true   "字段映射内容"
// @Success      200      {object}  map[string]interface{}    "保存后的字段映射"
// @Failure      400      {object}  errors.AppError           "请求参数错误"
// @Failure      403      {object}  errors.AppError           "无权限操作"
// @Failure      404      {object}  errors.AppError           "银行口径或口径段不存在"
// @Failure      409      {object}  errors.AppError           "已发布版本不可修改"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/drafts/{bbId}/mappings [put]
// @Router       /knowledge-bases/{id}/basis/drafts/{bbId}/mappings/{mapId} [put]
func (h *ReportingBasisHandler) UpsertMapping(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleContributor)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.basisService == nil {
		_ = c.Error(errors.NewInternalServerError("reporting basis service is not configured"))
		return
	}
	bbID := strings.TrimSpace(c.Param("bbId"))
	if bbID == "" {
		_ = c.Error(errors.NewBadRequestError("bank_basis_id is required"))
		return
	}

	var req UpsertItemMappingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(errors.NewBadRequestError("invalid mapping payload").WithDetails(err.Error()))
		return
	}
	if req.MappingMethod != nil && *req.MappingMethod != "" && !req.MappingMethod.IsValid() {
		_ = c.Error(errors.NewBadRequestError("invalid mapping_method"))
		return
	}
	if req.Satisfaction != nil && *req.Satisfaction != "" && !req.Satisfaction.IsValid() {
		_ = c.Error(errors.NewBadRequestError("invalid satisfaction"))
		return
	}

	mapID := strings.TrimSpace(c.Param("mapId"))
	if mapID == "" {
		mapID = strings.TrimSpace(req.ID)
	}
	mapping := &types.ItemMapping{
		ID:               mapID,
		TenantID:         kb.TenantID,
		KnowledgeBaseID:  kb.ID,
		SegmentID:        strings.TrimSpace(req.SegmentID),
		ReportingItemID:  strings.TrimSpace(req.ReportingItemID),
		SourceSystem:     req.SourceSystem,
		Screen:           req.Screen,
		ScreenField:      req.ScreenField,
		BusinessRule:     req.BusinessRule,
		Remarks:          req.Remarks,
		MappingMethod:    req.MappingMethod,
		Expression:       req.Expression,
		SourceFields:     req.SourceFields,
		Measure:          req.Measure,
		DimensionFilter:  req.DimensionFilter,
		Satisfaction:     req.Satisfaction,
		SatisfactionNote: req.SatisfactionNote,
		OpenQuestion:     req.OpenQuestion,
	}
	saved, err := h.basisService.UpsertMapping(c.Request.Context(), kb.TenantID, kb.ID, bbID, mapping)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    saved,
	})
}

// PublishDraft godoc
// @Summary      发布银行口径草稿
// @Description  将草稿发布为不可变版本，自动关闭上一开放版本的失效日期并校验生效区间不重叠（Editor 及以上可操作）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id       path      string                    true  "空间ID"
// @Param        bbId     path      string                    true  "银行口径草稿ID"
// @Param        request  body      PublishBasisDraftRequest  true  "发布参数（生效日期与修订说明）"
// @Success      200      {object}  map[string]interface{}    "已发布版本"
// @Failure      400      {object}  errors.AppError           "请求参数错误"
// @Failure      403      {object}  errors.AppError           "无权限操作"
// @Failure      404      {object}  errors.AppError           "草稿不存在"
// @Failure      409      {object}  errors.AppError           "版本已发布或生效区间重叠"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/drafts/{bbId}/publish [post]
func (h *ReportingBasisHandler) PublishDraft(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleEditor)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.basisService == nil {
		_ = c.Error(errors.NewInternalServerError("reporting basis service is not configured"))
		return
	}
	bbID := strings.TrimSpace(c.Param("bbId"))
	if bbID == "" {
		_ = c.Error(errors.NewBadRequestError("bank_basis_id is required"))
		return
	}
	var req PublishBasisDraftRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(errors.NewBadRequestError("invalid publish payload").WithDetails(err.Error()))
		return
	}
	effFrom, err := time.Parse(basisQueryDateLayout, strings.TrimSpace(req.EffectiveFrom))
	if err != nil {
		_ = c.Error(errors.NewBadRequestError("effective_from must be YYYY-MM-DD"))
		return
	}

	userID, _ := types.UserIDFromContext(c.Request.Context())
	published, err := h.basisService.PublishDraft(c.Request.Context(), kb.ID, bbID, effFrom, req.ChangeNote, userID)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    published,
	})
}

// CreateImport godoc
// @Summary      创建口径导入任务
// @Description  支持 multipart 上传 Excel 文件或通过 JSON 指定空间内已入库文档，创建异步分析与去标识化预览任务（Contributor 及以上可操作）
// @Tags         口径库
// @Accept       json
// @Accept       mpfd
// @Produce      json
// @Param        id       path      string                                    true   "空间ID"
// @Param        request  body      types.CreateBasisKnowledgeImportRequest   false  "已入库文档导入参数（JSON）"
// @Param        file     formData  file                                      false  "上传的 Excel 文件（multipart）"
// @Param        target   formData  string                                    false  "导入目标：standard 或 bank"
// @Success      201      {object}  map[string]interface{}                    "导入任务"
// @Failure      400      {object}  errors.AppError                           "请求参数错误"
// @Failure      403      {object}  errors.AppError                           "无权限操作"
// @Failure      404      {object}  errors.AppError                           "空间或文档不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/imports [post]
func (h *ReportingBasisHandler) CreateImport(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleContributor)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.importService == nil {
		_ = c.Error(errors.NewInternalServerError("basis import service is not configured"))
		return
	}

	userID, _ := types.UserIDFromContext(c.Request.Context())
	contentType := strings.ToLower(c.GetHeader("Content-Type"))
	if strings.HasPrefix(contentType, "multipart/form-data") {
		fh, err := c.FormFile("file")
		if err != nil {
			_ = c.Error(errors.NewBadRequestError("file is required for multipart import").WithDetails(err.Error()))
			return
		}
		f, err := fh.Open()
		if err != nil {
			_ = c.Error(errors.NewBadRequestError("failed to open uploaded file").WithDetails(err.Error()))
			return
		}
		defer func() { _ = f.Close() }()

		rawBytes, err := io.ReadAll(io.LimitReader(f, maxBasisImportUploadBytes+1))
		if err != nil {
			_ = c.Error(errors.NewBadRequestError("failed to read uploaded file").WithDetails(err.Error()))
			return
		}
		if len(rawBytes) == 0 {
			_ = c.Error(errors.NewBadRequestError("uploaded file is empty"))
			return
		}
		if len(rawBytes) > maxBasisImportUploadBytes {
			_ = c.Error(errors.NewBadRequestError("uploaded file exceeds 50MB limit"))
			return
		}

		target := resolveImportTarget(types.BasisImportTarget(strings.TrimSpace(c.PostForm("target"))), kb)
		if !target.IsValid() {
			_ = c.Error(errors.NewBadRequestError("target must be standard or bank"))
			return
		}
		systemCode := types.ReportingSystemCode(strings.TrimSpace(c.PostForm("system_code")))
		if systemCode != "" && !systemCode.IsValid() {
			_ = c.Error(errors.NewBadRequestError("invalid system_code"))
			return
		}
		versionLabel := strings.TrimSpace(c.PostForm("version_label"))

		job, err := h.importService.CreateImportFromUpload(
			c.Request.Context(), kb.ID, userID, fh.Filename, rawBytes, target, systemCode, versionLabel,
		)
		if err != nil {
			writeReportingBasisError(c, err)
			return
		}
		c.JSON(http.StatusCreated, gin.H{
			"success": true,
			"data":    job,
		})
		return
	}

	var req types.CreateBasisKnowledgeImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(errors.NewBadRequestError("invalid import payload").WithDetails(err.Error()))
		return
	}
	req.KnowledgeID = strings.TrimSpace(req.KnowledgeID)
	if req.KnowledgeID == "" {
		_ = c.Error(errors.NewBadRequestError("knowledge_id is required"))
		return
	}
	target := resolveImportTarget(req.Target, kb)
	if !target.IsValid() {
		_ = c.Error(errors.NewBadRequestError("target must be standard or bank"))
		return
	}
	if req.SystemCode != "" && !req.SystemCode.IsValid() {
		_ = c.Error(errors.NewBadRequestError("invalid system_code"))
		return
	}

	job, err := h.importService.CreateImportFromKnowledge(
		c.Request.Context(), kb.ID, userID, req.KnowledgeID, target, req.SystemCode, strings.TrimSpace(req.VersionLabel),
	)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data":    job,
	})
}

// ListImports godoc
// @Summary      获取口径导入任务列表
// @Description  获取当前空间最近的口径导入任务列表（Viewer 及以上可读）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id     path      string  true   "空间ID"
// @Param        limit  query     int     false  "返回条数上限"
// @Success      200    {object}  map[string]interface{}  "导入任务列表"
// @Failure      400    {object}  errors.AppError         "请求参数错误"
// @Failure      403    {object}  errors.AppError         "无权限访问"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/imports [get]
func (h *ReportingBasisHandler) ListImports(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleViewer)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.importService == nil {
		_ = c.Error(errors.NewInternalServerError("basis import service is not configured"))
		return
	}
	limitPtr, err := parseOptionalPositiveInt(c.Query("limit"), "limit")
	if err != nil {
		_ = c.Error(err)
		return
	}
	limit := 0
	if limitPtr != nil {
		limit = *limitPtr
	}
	jobs, err := h.importService.ListImportJobs(c.Request.Context(), kb.ID, limit)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    jobs,
	})
}

// GetImportJob godoc
// @Summary      获取口径导入任务详情
// @Description  查询导入任务状态、抽取方案、去标识化命中清单及预览结果（Viewer 及以上可读）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id     path      string  true  "空间ID"
// @Param        jobId  path      string  true  "导入任务ID"
// @Success      200    {object}  map[string]interface{}  "导入任务详情"
// @Failure      400    {object}  errors.AppError         "请求参数错误"
// @Failure      403    {object}  errors.AppError         "无权限访问"
// @Failure      404    {object}  errors.AppError         "任务不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/imports/{jobId} [get]
func (h *ReportingBasisHandler) GetImportJob(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleViewer)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.importService == nil {
		_ = c.Error(errors.NewInternalServerError("basis import service is not configured"))
		return
	}
	jobID := strings.TrimSpace(c.Param("jobId"))
	if jobID == "" {
		_ = c.Error(errors.NewBadRequestError("job_id is required"))
		return
	}
	job, err := h.importService.GetImportJob(c.Request.Context(), kb.ID, jobID)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    job,
	})
}

// UpdateImportPlan godoc
// @Summary      调整导入抽取方案或去标识化替换词
// @Description  手工调整抽取方案或补充自定义替换词并重新生成确定性预览（Contributor 及以上可操作）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id       path      string                              true  "空间ID"
// @Param        jobId    path      string                              true  "导入任务ID"
// @Param        request  body      types.UpdateBasisImportPlanRequest  true  "调整后的方案或自定义替换词"
// @Success      200      {object}  map[string]interface{}              "更新后的导入任务"
// @Failure      400      {object}  errors.AppError                     "请求参数错误"
// @Failure      403      {object}  errors.AppError                     "无权限操作"
// @Failure      404      {object}  errors.AppError                     "任务不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/imports/{jobId}/plan [post]
func (h *ReportingBasisHandler) UpdateImportPlan(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleContributor)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.importService == nil {
		_ = c.Error(errors.NewInternalServerError("basis import service is not configured"))
		return
	}
	jobID := strings.TrimSpace(c.Param("jobId"))
	if jobID == "" {
		_ = c.Error(errors.NewBadRequestError("job_id is required"))
		return
	}
	var req types.UpdateBasisImportPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(errors.NewBadRequestError("invalid update plan payload").WithDetails(err.Error()))
		return
	}
	job, err := h.importService.UpdateImportPlan(c.Request.Context(), kb.ID, jobID, &req)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    job,
	})
}

// ApplyImportJob godoc
// @Summary      确认应用口径导入结果
// @Description  将审核后的导入结果写入银行口径草稿（Contributor 及以上）或监管标准口径库（Editor 及以上），并保存格式档案
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id       path      string                         true   "空间ID"
// @Param        jobId    path      string                         true   "导入任务ID"
// @Param        request  body      types.ApplyBasisImportRequest  false  "应用参数与格式档案名称"
// @Success      200      {object}  map[string]interface{}         "应用结果"
// @Failure      400      {object}  errors.AppError                "请求参数错误"
// @Failure      403      {object}  errors.AppError                "无权限操作"
// @Failure      404      {object}  errors.AppError                "任务不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/imports/{jobId}/apply [post]
func (h *ReportingBasisHandler) ApplyImportJob(c *gin.Context) {
	kb, role, err := h.authorizeBasisSpace(c, types.SpaceRoleContributor)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.importService == nil {
		_ = c.Error(errors.NewInternalServerError("basis import service is not configured"))
		return
	}
	jobID := strings.TrimSpace(c.Param("jobId"))
	if jobID == "" {
		_ = c.Error(errors.NewBadRequestError("job_id is required"))
		return
	}

	job, err := h.importService.GetImportJob(c.Request.Context(), kb.ID, jobID)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if job.Target == types.BasisImportTargetStandard && !role.HasPermission(types.SpaceRoleEditor) {
		_ = c.Error(errors.NewForbiddenError("Editor or Space Admin role is required to apply Standard Basis imports"))
		return
	}

	var req types.ApplyBasisImportRequest
	if c.Request.Body != nil && c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil && !stderrors.Is(err, io.EOF) {
			_ = c.Error(errors.NewBadRequestError("invalid apply payload").WithDetails(err.Error()))
			return
		}
	}

	userID, _ := types.UserIDFromContext(c.Request.Context())
	result, err := h.importService.ApplyImportJob(c.Request.Context(), kb.ID, jobID, userID, &req)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}

// ExportTableWide godoc
// @Summary      导出单表宽表 Excel
// @Description  按 EAST/一表通宽表版式导出单张报送表口径，所有内容均经租户来源银行匿名过滤，不输出人名列（Viewer 及以上可导出）
// @Tags         口径库
// @Produce      application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Param        id       path      string  true   "空间ID"
// @Param        tableId  path      string  true   "报送表ID"
// @Param        style    query     string  false  "导出样式，默认 east_wide"
// @Param        period   query     string  false  "报送期（YYYY-MM-DD）"
// @Success      200      {file}    binary  "匿名化宽表 Excel 文件"
// @Failure      400      {object}  errors.AppError  "请求参数错误"
// @Failure      403      {object}  errors.AppError  "无权限访问"
// @Failure      404      {object}  errors.AppError  "报送表不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/tables/{tableId}/export [get]
func (h *ReportingBasisHandler) ExportTableWide(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleViewer)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	tableID := strings.TrimSpace(c.Param("tableId"))
	if tableID == "" {
		_ = c.Error(errors.NewBadRequestError("table_id is required"))
		return
	}
	h.serveWideExport(c, kb, []string{tableID})
}

// ExportTablesWide godoc
// @Summary      批量导出宽表 Excel
// @Description  按 EAST/一表通宽表版式导出多张报送表口径（含目录页），所有内容均经租户来源银行匿名过滤（Viewer 及以上可导出）
// @Tags         口径库
// @Produce      application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Param        id         path      string  true   "空间ID"
// @Param        table_ids  query     string  false  "逗号分隔的报送表ID列表，省略时导出空间内全部报送表"
// @Param        style      query     string  false  "导出样式，默认 east_wide"
// @Param        period     query     string  false  "报送期（YYYY-MM-DD）"
// @Success      200        {file}    binary  "匿名化宽表 Excel 文件"
// @Failure      400        {object}  errors.AppError  "请求参数错误"
// @Failure      403        {object}  errors.AppError  "无权限访问"
// @Failure      404        {object}  errors.AppError  "报送表不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/export [get]
func (h *ReportingBasisHandler) ExportTablesWide(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleViewer)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	tableIDs := splitCommaQuery(c.Query("table_ids"))
	h.serveWideExport(c, kb, tableIDs)
}

func (h *ReportingBasisHandler) serveWideExport(c *gin.Context, kb *types.KnowledgeBase, tableIDs []string) {
	if h.basisService == nil {
		_ = c.Error(errors.NewInternalServerError("reporting basis service is not configured"))
		return
	}
	style := strings.TrimSpace(c.Query("style"))
	if style != "" && style != basisExportStyleEastWide {
		_ = c.Error(errors.NewBadRequestError("unsupported export style; only east_wide is supported"))
		return
	}
	period, err := parseOptionalBasisDate(c.Query("period"), "period")
	if err != nil {
		_ = c.Error(err)
		return
	}

	ctx := c.Request.Context()
	canReadStandard := h.canCallerReadStandardsForTables(c, kb, tableIDs)

	rawXLSX, filename, err := h.basisService.ExportWideExcel(ctx, kb.TenantID, kb.ID, tableIDs, period, canReadStandard)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}

	disposition := fmt.Sprintf(
		`attachment; filename="%s"; filename*=UTF-8''%s`,
		basisExportFallbackASCIIFn,
		url.PathEscape(filename),
	)
	c.Header("Content-Disposition", disposition)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, basisExcelContentType, rawXLSX)
}

// Search godoc
// @Summary      模糊搜索报送项与口径段
// @Description  按中文名、编码、拼音、拼音首字母和口径段名称搜索空间内的报送项与口径段（Viewer 及以上可读）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id      path      string  true   "空间ID"
// @Param        q       query     string  true   "搜索关键词"
// @Param        system  query     string  false  "报送体系代码（east/one_table/r1104/fin_base_data/pboc_central）"
// @Param        limit   query     int     false  "返回条数上限"
// @Success      200     {object}  map[string]interface{}  "搜索结果"
// @Failure      400     {object}  errors.AppError         "请求参数错误"
// @Failure      403     {object}  errors.AppError         "无权限访问"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/search [get]
func (h *ReportingBasisHandler) Search(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleViewer)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.basisService == nil {
		_ = c.Error(errors.NewInternalServerError("reporting basis service is not configured"))
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	systemCode := types.ReportingSystemCode(strings.TrimSpace(c.Query("system")))
	if systemCode != "" && !systemCode.IsValid() {
		_ = c.Error(errors.NewBadRequestError("invalid system code"))
		return
	}
	limitPtr, err := parseOptionalPositiveInt(c.Query("limit"), "limit")
	if err != nil {
		_ = c.Error(err)
		return
	}
	limit := 0
	if limitPtr != nil {
		limit = *limitPtr
	}

	res, err := h.basisService.Search(c.Request.Context(), kb.ID, systemCode, q, limit)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    res,
	})
}

// GetDocumentSummaries godoc
// @Summary      获取文档生成的监管口径摘要徽标
// @Description  批量查询空间内文档生成的监管口径版本、报送表数和报送项数（Q46 文档徽标，Viewer 及以上可读）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id             path      string  true   "空间ID"
// @Param        knowledge_ids  query     string  true   "逗号分隔的文档ID列表"
// @Success      200            {object}  map[string]interface{}  "文档ID到口径摘要的映射"
// @Failure      400            {object}  errors.AppError         "请求参数错误"
// @Failure      403            {object}  errors.AppError         "无权限访问"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/basis/document-summaries [get]
func (h *ReportingBasisHandler) GetDocumentSummaries(c *gin.Context) {
	kb, _, err := h.authorizeBasisSpace(c, types.SpaceRoleViewer)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	if h.basisService == nil {
		_ = c.Error(errors.NewInternalServerError("reporting basis service is not configured"))
		return
	}
	knowledgeIDs := splitCommaQuery(c.Query("knowledge_ids"))
	summaries, err := h.basisService.GetDocumentSummaries(c.Request.Context(), kb.TenantID, kb.ID, knowledgeIDs)
	if err != nil {
		writeReportingBasisError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    summaries,
	})
}

func (h *ReportingBasisHandler) authorizeBasisSpace(
	c *gin.Context,
	requiredRole types.SpaceRole,
) (*types.KnowledgeBase, types.SpaceRole, error) {
	ctx := c.Request.Context()
	if h == nil || h.kbService == nil {
		return nil, "", errors.NewInternalServerError("reporting basis handler is not configured")
	}
	// Reporting basis endpoints are strictly JWT-session-only (never Member/Tenant API keys).
	if types.IsMemberAPIKeyContext(ctx) {
		return nil, "", errors.NewForbiddenError("API keys cannot access reporting basis endpoints")
	}
	if _, isTenantAPIKey := types.TenantAPIKeyScopeFromContext(ctx); isTenantAPIKey {
		return nil, "", errors.NewForbiddenError("API keys cannot access reporting basis endpoints")
	}

	kbID := strings.TrimSpace(c.Param("id"))
	if kbID == "" {
		return nil, "", errors.NewBadRequestError("space_id is required")
	}

	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 {
		return nil, "", errors.NewUnauthorizedError("Unauthorized")
	}

	kb, err := h.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil {
		if stderrors.Is(err, gorm.ErrRecordNotFound) || stderrors.Is(err, repository.ErrKnowledgeBaseNotFound) || stderrors.Is(err, access.ErrNotFound) {
			return nil, "", errors.NewNotFoundError("Space not found")
		}
		if appErr, ok := errors.IsAppError(err); ok {
			return nil, "", appErr
		}
		return nil, "", err
	}
	if kb == nil {
		return nil, "", errors.NewNotFoundError("Space not found")
	}

	var spaceRoles access.SpaceRoleLookup
	if h.spaceRoles != nil {
		spaceRoles = h.spaceRoles
	}
	grant, err := access.ResolveKB(ctx, access.KBRequest{
		Caller:     caller,
		SpaceRoles: spaceRoles,
	}, kb, requiredRole.ToOrgMemberRole(), h.kbShareService, nil)
	if err != nil {
		switch {
		case stderrors.Is(err, access.ErrUnauthorized):
			return nil, "", errors.NewUnauthorizedError("Unauthorized")
		case stderrors.Is(err, access.ErrNotFound):
			return nil, "", errors.NewNotFoundError("Space not found")
		case stderrors.Is(err, access.ErrForbidden):
			return nil, "", errors.NewForbiddenError("Permission denied for reporting basis operation")
		default:
			return nil, "", err
		}
	}
	if grant == nil || !grant.SpaceRole.HasPermission(requiredRole) {
		return nil, "", errors.NewForbiddenError("Insufficient Space role for reporting basis operation")
	}
	return kb, grant.SpaceRole, nil
}

// canCallerReadSpace implements Q-C fail-closed authorization checks against a
// separate Standard Basis Space: returns true ONLY when access.ResolveKB grants
// Viewer+ permission on targetKBID.
func (h *ReportingBasisHandler) canCallerReadSpace(c *gin.Context, targetKBID string) bool {
	targetKBID = strings.TrimSpace(targetKBID)
	if targetKBID == "" || h == nil || h.kbService == nil {
		return false
	}
	ctx := c.Request.Context()
	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 {
		return false
	}
	stdKB, err := h.kbService.GetKnowledgeBaseByIDOnly(ctx, targetKBID)
	if err != nil || stdKB == nil {
		return false
	}
	var spaceRoles access.SpaceRoleLookup
	if h.spaceRoles != nil {
		spaceRoles = h.spaceRoles
	}
	grant, err := access.ResolveKB(ctx, access.KBRequest{
		Caller:     caller,
		SpaceRoles: spaceRoles,
	}, stdKB, types.OrgRoleViewer, h.kbShareService, nil)
	return err == nil && grant != nil && grant.SpaceRole.HasPermission(types.SpaceRoleViewer)
}

func (h *ReportingBasisHandler) canCallerReadStandardsForTables(
	c *gin.Context,
	kb *types.KnowledgeBase,
	tableIDs []string,
) bool {
	ctx := c.Request.Context()
	foreignStdKBs := make(map[string]struct{})
	if len(tableIDs) > 0 {
		for _, tid := range tableIDs {
			tbl, err := h.basisService.GetTable(ctx, tid)
			if err != nil || tbl == nil {
				continue
			}
			if tbl.KnowledgeBaseID != kb.ID {
				foreignStdKBs[tbl.KnowledgeBaseID] = struct{}{}
			}
		}
	} else {
		tree, err := h.basisService.GetTree(ctx, kb.TenantID, kb.ID)
		if err != nil {
			return false
		}
		for _, node := range tree {
			for _, tt := range node.Tables {
				if tt != nil && tt.Table != nil && tt.Table.KnowledgeBaseID != kb.ID {
					foreignStdKBs[tt.Table.KnowledgeBaseID] = struct{}{}
				}
			}
		}
	}
	for stdKBID := range foreignStdKBs {
		if !h.canCallerReadSpace(c, stdKBID) {
			return false
		}
	}
	return true
}

func resolveImportTarget(explicit types.BasisImportTarget, kb *types.KnowledgeBase) types.BasisImportTarget {
	if explicit != "" {
		return explicit
	}
	if kb != nil {
		switch kb.ReportingBasisRole() {
		case types.BasisRoleStandard:
			return types.BasisImportTargetStandard
		case types.BasisRoleBank:
			return types.BasisImportTargetBank
		}
	}
	return ""
}

func parseOptionalBasisDate(raw, paramName string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parsed, err := time.Parse(basisQueryDateLayout, raw)
	if err != nil {
		return nil, errors.NewBadRequestError(fmt.Sprintf("invalid %s: expected YYYY-MM-DD", paramName))
	}
	return &parsed, nil
}

func parseOptionalPositiveInt(raw, paramName string) (*int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return nil, errors.NewBadRequestError(fmt.Sprintf("invalid %s: expected positive integer", paramName))
	}
	return &v, nil
}

func splitCommaQuery(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

func writeReportingBasisError(c *gin.Context, err error) {
	if err == nil {
		return
	}
	if appErr, ok := errors.IsAppError(err); ok {
		_ = c.Error(appErr)
		return
	}
	switch {
	case stderrors.Is(err, basis.ErrImportLabelingModelNotConfigured):
		_ = c.Error(errors.NewImportPrerequisiteError(err.Error()))
	case stderrors.Is(err, basis.ErrImportInvalidRequest),
		stderrors.Is(err, basis.ErrImportInvalidPlan):
		_ = c.Error(errors.NewBadRequestError(err.Error()))
	case stderrors.Is(err, repository.ErrBasisNotDraft),
		stderrors.Is(err, repository.ErrBasisDraftAlreadyExists),
		stderrors.Is(err, repository.ErrBasisPeriodOverlap),
		stderrors.Is(err, basis.ErrImportJobNotReady):
		_ = c.Error(errors.NewConflictError(err.Error()))
	case stderrors.Is(err, repository.ErrReportingSystemVersionNotFound),
		stderrors.Is(err, repository.ErrReportingTableNotFound),
		stderrors.Is(err, repository.ErrReportingItemNotFound),
		stderrors.Is(err, repository.ErrBankBasisNotFound),
		stderrors.Is(err, repository.ErrBasisSegmentNotFound),
		stderrors.Is(err, repository.ErrItemMappingNotFound),
		stderrors.Is(err, repository.ErrBasisFormatProfileNotFound),
		stderrors.Is(err, repository.ErrBasisImportJobNotFound),
		stderrors.Is(err, gorm.ErrRecordNotFound),
		stderrors.Is(err, access.ErrNotFound):
		_ = c.Error(errors.NewNotFoundError(err.Error()))
	case stderrors.Is(err, access.ErrUnauthorized):
		_ = c.Error(errors.NewUnauthorizedError("Unauthorized"))
	case stderrors.Is(err, access.ErrForbidden):
		_ = c.Error(errors.NewForbiddenError("Permission denied"))
	default:
		_ = c.Error(errors.NewInternalServerError(err.Error()))
	}
}
