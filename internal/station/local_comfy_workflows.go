package station

import (
	"wechat-bot/internal/comfyui/workflow"
)

const (
	localComfyWorkflowRegistryFile = workflow.RegistryFile
	localComfyWorkflowMaxJSON      = workflow.MaxJSON
)

type localComfyWorkflow = workflow.Workflow
type localComfyWorkflowParameter = workflow.Parameter
type localComfyWorkflowRecord = workflow.Record
type localComfyWorkflowRegistry = workflow.Registry
type localComfyWorkflowView = workflow.View

func loadLocalComfyWorkflows(root string) ([]localComfyWorkflow, error) { return workflow.Load(root) }
func localComfyBuildWorkflow(root, version string, record localComfyWorkflowRecord) (localComfyWorkflow, error) {
	return workflow.Build(root, version, record)
}
func localComfyWorkflowViews(items []localComfyWorkflow) []localComfyWorkflowView {
	return workflow.Views(items)
}
func localComfyGraphName(name string) bool             { return workflow.GraphName(name) }
func localComfyFinite(v float64) bool                  { return workflow.Finite(v) }
func localComfyDigest(raw []byte) string               { return workflow.Digest(raw) }
func localComfyStrictDecode(raw []byte, out any) error { return workflow.StrictDecode(raw, out) }
func localComfySafeDirectory(path string) bool         { return workflow.SafeDirectory(path) }
func localComfyReadRegular(path string, limit int) ([]byte, error) {
	return workflow.ReadRegular(path, limit)
}
func loadStarterGraph(version string, record localComfyWorkflowRecord) (localComfyWorkflow, error) {
	return workflow.LoadGraph("comfy_starters", version, record, localComfyStarters)
}
