package assistantwire

const (
	// CapabilityCatalogV1 is the manager's unified capabilities read contract.
	CapabilityCatalogV1 = "capabilities_catalog_v1"

	CapabilitiesCatalogPath  = "/api/v1/assistant/capabilities"
	CapabilitiesCatalogRoute = "GET " + CapabilitiesCatalogPath
	CapabilitiesDetailRoute  = "GET " + CapabilitiesCatalogPath + "/{kind}/{id}"
)

func init() {
	// The catalog path already forwards the extension guest-capability probe through Routes.
	Routes = append(Routes, CapabilitiesDetailRoute)
}
