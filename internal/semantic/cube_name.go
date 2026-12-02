package semantic

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// reservedCubeNamePattern is the tenant namespace used for published Cube
// model names. Tenant-local model slugs must not start with it; otherwise a
// user could claim a name that can collide with another tenant's generated
// Cube name.
var reservedCubeNamePattern = regexp.MustCompile(`^t\d+_`)

// CubeName converts a tenant-local model slug into the global Cube model
// name. Cube compiles every model file from every tenant in one namespace:
// "orders" in tenant 1 and tenant 2 would otherwise produce two
// "orders" cubes and fail the whole deployment's compile. The generated name
// mirrors the deployer's filename namespace (t<tenant>_<slug>) and is
// translated back before it reaches the studio or agent users.
func CubeName(tenantID uint64, slug string) string {
	return fmt.Sprintf("t%d_%s", tenantID, slug)
}

// SplitCubeName extracts a generated Cube name's owning tenant and
// tenant-local slug. It returns ok=false for model names that are not
// namespaced (legacy deployments predating this scheme).
func SplitCubeName(cubeName string) (tenantID uint64, slug string, ok bool) {
	if !reservedCubeNamePattern.MatchString(cubeName) {
		return 0, "", false
	}
	parts := strings.SplitN(cubeName, "_", 2)
	if len(parts) == 2 {
		if id, err := strconv.ParseUint(parts[0][1:], 10, 64); err == nil && parts[1] != "" {
			return id, parts[1], true
		}
	}
	return 0, "", false
}

// ReservedCubeName reports whether a tenant-local model slug conflicts with
// the generated t<tenantID>_ namespace. Such slugs are rejected at save time
// because another workspace's model can legally produce that Cube name.
func ReservedCubeName(slug string) bool {
	return reservedCubeNamePattern.MatchString(slug)
}
