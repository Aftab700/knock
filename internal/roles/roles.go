// Package roles defines zone roles and their cumulative access levels.
package roles

const (
	Reader        = "reader"
	RuleManager   = "rule_manager"
	ZoneManager   = "zone_manager"
	Administrator = "administrator"
)

// ValidZoneRole reports whether a role can be assigned to a zone member.
// Administrator is a server-wide role, never a zone membership.
func ValidZoneRole(role string) bool {
	return role == Reader || role == RuleManager || role == ZoneManager
}

// Allows reports whether role includes the access granted by required.
// Unknown roles and requirements are denied, including for administrators.
func Allows(role, required string) bool {
	switch required {
	case Reader:
		return role == Reader || role == RuleManager || role == ZoneManager || role == Administrator
	case RuleManager:
		return role == RuleManager || role == ZoneManager || role == Administrator
	case ZoneManager:
		return role == ZoneManager || role == Administrator
	default:
		return false
	}
}
