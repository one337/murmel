package gumble

// Version represents a Mumble client or server version.
type Version struct {
	// The version in the legacy format: bits 16-31 are the major version,
	// bits 8-15 the minor version and bits 0-7 the patch version (minor
	// and patch capped at 255).
	Version uint32
	// The version in the format of Mumble 1.5 (major<<48 | minor<<32 |
	// patch<<16), or 0 if the peer did not send it.
	V2 uint64
	// The name of the client.
	Release string
	// The operating system name.
	OS string
	// The operating system version.
	OSVersion string
}

// Full returns the version in the format of Mumble 1.5: V2 if the peer
// sent it, otherwise the legacy Version converted (0 if neither is known).
func (v *Version) Full() uint64 {
	return fullVersion(v.V2, v.Version)
}

// SemanticVersion returns the version's semantic version components.
func (v *Version) SemanticVersion() (major, minor, patch uint16) {
	return versionComponents(v.Full())
}

// versionFromComponents encodes a version in the format of Mumble 1.5
// (Version.h fromComponents).
func versionFromComponents(major, minor, patch uint16) uint64 {
	return uint64(major)<<48 | uint64(minor)<<32 | uint64(patch)<<16
}

// versionComponents splits a version in the format of Mumble 1.5.
func versionComponents(v uint64) (major, minor, patch uint16) {
	return uint16(v >> 48), uint16(v >> 32), uint16(v >> 16)
}

// fullVersion returns v2, or the legacy version v1 converted when v2 is 0,
// like Mumble's getVersion (ProtoUtils.cpp) and fromLegacyVersion
// (Version.h).
func fullVersion(v2 uint64, v1 uint32) uint64 {
	if v2 != 0 {
		return v2
	}
	return versionFromComponents(uint16(v1>>16), uint16(v1>>8&0xFF), uint16(v1&0xFF))
}

// legacyVersion encodes a version in the legacy format; minor and patch
// above 255 are capped, like Mumble's toLegacyVersion (Version.h).
func legacyVersion(v uint64) uint32 {
	major, minor, patch := versionComponents(v)
	return uint32(major)<<16 | uint32(min(minor, 0xFF))<<8 | uint32(min(patch, 0xFF))
}
