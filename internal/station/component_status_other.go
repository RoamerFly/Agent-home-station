//go:build !windows

package station

func inspectNativePreview(discoveredToolPackage, string) *nativeComponentStatus {
	return &nativeComponentStatus{Issue: "unsupported_platform"}
}
