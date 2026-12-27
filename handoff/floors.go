package handoff

import (
	"fmt"
	"maps"
)

type depFloor struct {
	minVersion uint64
	blocked    bool
	reason     string
}

type adviceFloor struct {
	seq           uint64
	revokedGen    uint64
	maxGen        uint64
	minClaimRevs  map[string]uint64
	minSourceGens map[string]uint64
}

func (c *AdviceCatalog) ensureFloorLocked(key AdviceKey) *adviceFloor {
	f, ok := c.floors[key]
	if !ok {
		f = &adviceFloor{
			minClaimRevs:  make(map[string]uint64),
			minSourceGens: make(map[string]uint64),
		}
		c.floors[key] = f
	}
	return f
}

func (c *AdviceCatalog) firstRevokedIdentityLocked(tenant string, rec *SupportRecord) string {
	if rec == nil || len(c.revokedIdentities) == 0 {
		return ""
	}
	if c.revokedIdentities[tenantNameKey{tenant: tenant, name: rec.SignerID}] {
		return rec.SignerID
	}
	if rec.WriterProvenance.SenderID != "" && c.revokedIdentities[tenantNameKey{tenant: tenant, name: rec.WriterProvenance.SenderID}] {
		return rec.WriterProvenance.SenderID
	}
	for _, w := range rec.WriterProvenance.WriterIDs {
		if c.revokedIdentities[tenantNameKey{tenant: tenant, name: w}] {
			return w
		}
	}
	for _, cl := range rec.Claims {
		if cl.AuthorID != "" && c.revokedIdentities[tenantNameKey{tenant: tenant, name: cl.AuthorID}] {
			return cl.AuthorID
		}
	}
	return ""
}

func (c *AdviceCatalog) withRevokedIdentitiesLocked(tenant string, inputs ApprovedInputs) ApprovedInputs {
	if len(c.revokedIdentities) == 0 {
		return inputs
	}
	merged := maps.Clone(inputs.RevokedIdentities)
	for tk, rev := range c.revokedIdentities {
		if rev && tk.tenant == tenant {
			if merged == nil {
				merged = make(map[string]bool)
			}
			merged[tk.name] = true
		}
	}
	inputs.RevokedIdentities = merged
	return inputs
}

func reasonRank(reason string) int {
	switch reason {
	case ReasonRevokedIdentity:
		return 4
	case ReasonConflict:
		return 3
	case ReasonAbsentSupport:
		return 2
	case ReasonStaleRevision:
		return 1
	default:
		return 0
	}
}

func mergeDepFloor(a, b depFloor) depFloor {
	out := a
	if b.blocked {
		out.blocked = true
	}
	switch {
	case b.minVersion > out.minVersion:
		out.minVersion = b.minVersion
		if !a.blocked || reasonRank(b.reason) >= reasonRank(out.reason) {
			out.reason = b.reason
		}
	case b.minVersion == out.minVersion:
		if b.blocked && !a.blocked && reasonRank(b.reason) > 0 {
			if reasonRank(b.reason) >= reasonRank(out.reason) {
				out.reason = b.reason
			}
		} else if reasonRank(b.reason) > reasonRank(out.reason) {
			out.reason = b.reason
		}
	default:
		if b.blocked && reasonRank(b.reason) >= reasonRank(out.reason) {
			out.reason = b.reason
		} else if reasonRank(b.reason) > reasonRank(out.reason) {
			out.reason = b.reason
		}
	}
	if (out.blocked || out.minVersion > 0) && out.reason == "" {
		out.reason = ReasonStaleRevision
	}
	return out
}

func isUnconditionalRevocation(minVersion uint64, reason string) bool {
	return minVersion == 0 || reason == ReasonConflict || reason == ReasonRevokedIdentity
}

func newDepFloor(minVersion uint64, reason string) depFloor {
	return depFloor{
		minVersion: minVersion,
		blocked:    isUnconditionalRevocation(minVersion, reason),
		reason:     reason,
	}
}

func depFloorMatches(df depFloor, actual uint64) bool {
	return df.blocked || (df.minVersion > 0 && actual < df.minVersion)
}

func advanceDepFloorLocked(m map[tenantNameKey]depFloor, tk tenantNameKey, minVersion uint64, reason string) depFloor {
	incoming := newDepFloor(minVersion, reason)
	m[tk] = mergeDepFloor(m[tk], incoming)
	return incoming
}

func (c *AdviceCatalog) snapshotMergedFloorsLocked(tenant string, f *adviceFloor) (map[string]depFloor, map[string]depFloor) {
	var cf, sf map[string]depFloor
	for tk, df := range c.claimFloors {
		if tk.tenant == tenant {
			if cf == nil {
				cf = make(map[string]depFloor)
			}
			cf[tk.name] = mergeDepFloor(cf[tk.name], df)
		}
	}
	for tk, df := range c.sourceFloors {
		if tk.tenant == tenant {
			if sf == nil {
				sf = make(map[string]depFloor)
			}
			sf[tk.name] = mergeDepFloor(sf[tk.name], df)
		}
	}
	if f != nil {
		for cid, rev := range f.minClaimRevs {
			if rev > 0 {
				if cf == nil {
					cf = make(map[string]depFloor)
				}
				cf[cid] = mergeDepFloor(cf[cid], depFloor{minVersion: rev, reason: ReasonStaleRevision})
			}
		}
		for room, gen := range f.minSourceGens {
			if gen > 0 {
				if sf == nil {
					sf = make(map[string]depFloor)
				}
				sf[room] = mergeDepFloor(sf[room], depFloor{minVersion: gen, reason: ReasonStaleRevision})
			}
		}
	}
	return cf, sf
}

func evalDepFloors(rec *SupportRecord, lookupClaim, lookupSource func(string) depFloor) (kind, name, reason string, got uint64, df depFloor, violated bool) {
	bestRank := -1
	consider := func(k, n string, actual uint64, cur depFloor) {
		if !depFloorMatches(cur, actual) {
			return
		}
		r := cur.reason
		if r == "" {
			r = ReasonStaleRevision
		}
		if rk := reasonRank(r); !violated || rk > bestRank {
			violated = true
			bestRank = rk
			kind, name, reason, got, df = k, n, r, actual, cur
		}
	}
	for _, cl := range rec.Claims {
		consider("claim", cl.ClaimID, cl.Revision, lookupClaim(cl.ClaimID))
	}
	for _, s := range rec.Sources {
		consider("source", s.Room, s.Generation, lookupSource(s.Room))
	}
	return kind, name, reason, got, df, violated
}

func (c *AdviceCatalog) evalFloorsLocked(tenant string, rec *SupportRecord, f *adviceFloor) (string, string, string, uint64, depFloor, bool) {
	return evalDepFloors(
		rec,
		func(cid string) depFloor {
			cur := c.claimFloors[tenantNameKey{tenant: tenant, name: cid}]
			if f != nil && f.minClaimRevs[cid] > 0 {
				cur = mergeDepFloor(cur, depFloor{minVersion: f.minClaimRevs[cid], reason: ReasonStaleRevision})
			}
			return cur
		},
		func(room string) depFloor {
			cur := c.sourceFloors[tenantNameKey{tenant: tenant, name: room}]
			if f != nil && f.minSourceGens[room] > 0 {
				cur = mergeDepFloor(cur, depFloor{minVersion: f.minSourceGens[room], reason: ReasonStaleRevision})
			}
			return cur
		},
	)
}

func (c *AdviceCatalog) checkDependencyFloorsErrorLocked(tenant string, rec *SupportRecord, f *adviceFloor) error {
	kind, name, reason, got, df, violated := c.evalFloorsLocked(tenant, rec, f)
	if !violated {
		return nil
	}
	sentinel := ErrStaleRevision
	if kind == "source" {
		sentinel = ErrStaleSource
	}
	switch reason {
	case ReasonRevokedIdentity:
		sentinel = ErrRevokedIdentity
	case ReasonConflict:
		sentinel = ErrConflict
	case ReasonAbsentSupport:
		sentinel = ErrAbsentSupport
	}
	if df.blocked {
		return fmt.Errorf("%w: %s %q unconditionally revoked in tenant %q (%s)", sentinel, kind, name, tenant, reason)
	}
	return fmt.Errorf("%w: %s %q version %d < floor %d", sentinel, kind, name, got, df.minVersion)
}

func applyFloorViolation(vr *VerificationResult, kind, name, reason string, blocked bool) {
	vr.Eligible = false
	vr.Quarantine = true
	vr.Reason = reason
	if blocked {
		vr.Detail = "revoked_" + kind + "_floor:" + name
		return
	}
	vr.Detail = "below_persisted_" + kind + "_floor:" + name
}

func applyDepFloors(vr *VerificationResult, claimFloors, sourceFloors map[string]depFloor) {
	if len(claimFloors) == 0 && len(sourceFloors) == 0 {
		return
	}
	kind, name, reason, _, df, violated := evalDepFloors(
		vr.Support,
		func(cid string) depFloor { return claimFloors[cid] },
		func(room string) depFloor { return sourceFloors[room] },
	)
	if violated {
		applyFloorViolation(vr, kind, name, reason, df.blocked)
	}
}

func (c *AdviceCatalog) firstRevokedApprovedClaimAuthorLocked(tenant string, rec *SupportRecord, claims []ApprovedClaim) string {
	if rec == nil || len(c.revokedIdentities) == 0 || len(claims) == 0 {
		return ""
	}
	for _, cl := range rec.Claims {
		for _, ac := range claims {
			if ac.Tenant == tenant && ac.ClaimID == cl.ClaimID {
				// Match verifyAdviceWithCell's first-entry-wins claimMap lookup.
				if ac.AuthorID != "" && c.revokedIdentities[tenantNameKey{tenant: tenant, name: ac.AuthorID}] {
					return ac.AuthorID
				}
				break
			}
		}
	}
	return ""
}

func (c *AdviceCatalog) applyLockedRevocations(tenant string, vr *VerificationResult, f *adviceFloor, approvedClaims []ApprovedClaim) {
	if vr == nil || vr.Support == nil {
		return
	}
	artifactVerified := vr.Eligible || vr.Lesson != nil || vr.VoteBank != nil
	if artifactVerified && vr.Reason != ReasonRevokedIdentity {
		if c.firstRevokedIdentityLocked(tenant, vr.Support) != "" ||
			c.firstRevokedApprovedClaimAuthorLocked(tenant, vr.Support, approvedClaims) != "" {
			vr.Eligible = false
			vr.Quarantine = true
			vr.Reason = ReasonRevokedIdentity
			vr.Detail = "concurrent_revoked_identity"
			return
		}
	}
	if !vr.Eligible {
		return
	}
	if kind, name, reason, _, df, violated := c.evalFloorsLocked(tenant, vr.Support, f); violated {
		applyFloorViolation(vr, kind, name, reason, df.blocked)
	}
}
