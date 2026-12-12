// Package marketplace 为市场能力兼容入口。
//
// v8.0 Batch 6 收敛：插件远程安装协议（Manifest + cosign 验签 + Installer）
// 与模板目录 / 注册表 / 部署 / 分布式部署实现（原 internal/agent/marketplace）
// 已统一归属 internal/marketplace——同一能力的实现只保留一份。本包仅保留
// 类型别名与构造器转发，不再承载任何逻辑。
//
// Deprecated: 请改用 internal/marketplace。
// Removed in v9.0.
package marketplace

import (
	canonical "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/marketplace"
)

// 部署状态常量（转发）。
const (
	DeployStatusPending   = canonical.DeployStatusPending
	DeployStatusDeploying = canonical.DeployStatusDeploying
	DeployStatusRunning   = canonical.DeployStatusRunning
	DeployStatusFailed    = canonical.DeployStatusFailed
	DeployStatusStopped   = canonical.DeployStatusStopped
)

type (
	// AgentTemplate  Agent 模板定义。
	AgentTemplate = canonical.AgentTemplate
	// ValidationResult 模板校验结果。
	ValidationResult = canonical.ValidationResult
	// TemplateStore 模板持久化存储接口。
	TemplateStore = canonical.TemplateStore
	// JSONFileStore JSON 文件模板存储。
	JSONFileStore = canonical.JSONFileStore
	// TemplateRegistry 模板注册表。
	TemplateRegistry = canonical.TemplateRegistry
	// RegistryOption 注册表构造选项。
	RegistryOption = canonical.RegistryOption
	// Catalog 远程模板目录。
	Catalog = canonical.Catalog
	// Deployer 模板部署器。
	Deployer = canonical.Deployer
	// DeployConfig 部署配置。
	DeployConfig = canonical.DeployConfig
	// DeployResult 部署结果。
	DeployResult = canonical.DeployResult
	// ClusterNode 集群节点描述。
	ClusterNode = canonical.ClusterNode
	// ClusterProvider 集群拓扑提供者。
	ClusterProvider = canonical.ClusterProvider
	// StateProvider 分布式状态提供者。
	StateProvider = canonical.StateProvider
	// LoadReporter 节点负载申报。
	LoadReporter = canonical.LoadReporter
	// HashRingProvider 一致性哈希环提供者。
	HashRingProvider = canonical.HashRingProvider
	// DeployStatus 部署状态。
	DeployStatus = canonical.DeployStatus
	// DeploymentRecord 分布式部署记录。
	DeploymentRecord = canonical.DeploymentRecord
	// DistributedDeployerConfig 分布式部署器配置。
	DistributedDeployerConfig = canonical.DistributedDeployerConfig
	// DistributedDeployer 分布式部署器。
	DistributedDeployer = canonical.DistributedDeployer
	// ClusterAdapter 集群适配器。
	ClusterAdapter = canonical.ClusterAdapter
	// ClusterAdapterConfig 集群适配器配置。
	ClusterAdapterConfig = canonical.ClusterAdapterConfig
	// Manifest 插件远程安装清单。
	Manifest = canonical.Manifest
	// InstallResult 插件安装结果。
	InstallResult = canonical.InstallResult
	// Installer 插件远程安装器。
	Installer = canonical.Installer
)

// NewJSONFileStore 构造 JSON 文件模板存储。
func NewJSONFileStore(path string) *JSONFileStore { return canonical.NewJSONFileStore(path) }

// WithStore 注入模板持久化存储。
func WithStore(s TemplateStore) RegistryOption { return canonical.WithStore(s) }

// NewTemplateRegistry 构造模板注册表。
func NewTemplateRegistry(opts ...RegistryOption) *TemplateRegistry {
	return canonical.NewTemplateRegistry(opts...)
}

// NewDeployer 构造模板部署器。
func NewDeployer(registry *TemplateRegistry) *Deployer { return canonical.NewDeployer(registry) }

// NewDistributedDeployer 构造分布式部署器。
func NewDistributedDeployer(deployer *Deployer, cluster ClusterProvider, cfg DistributedDeployerConfig) *DistributedDeployer {
	return canonical.NewDistributedDeployer(deployer, cluster, cfg)
}

// NewClusterAdapter 构造集群适配器。
func NewClusterAdapter(cfg ClusterAdapterConfig) *ClusterAdapter {
	return canonical.NewClusterAdapter(cfg)
}

// NewInstaller 构造插件安装器。
func NewInstaller() *Installer { return canonical.NewInstaller() }

// VerifyCosignSignature 验证 cosign 格式的 blob 签名。
func VerifyCosignSignature(payload []byte, signatureB64, publicKeyPEM string) error {
	return canonical.VerifyCosignSignature(payload, signatureB64, publicKeyPEM)
}
