# Bounded profile snapshot, union and authentication

This design is proposed. It extends the existing arrangement, rather than adding a
second geometry engine. The first class is a scene of finite lines, arcs and circles,
including locked reference entities. A consumer can publish its regions, select an
exact set from that publication, join them and authenticate the result under one
caller-owned resource meter. It gets no partial result on refusal or cancellation.
This API does not certify a `Partial` edge whose `TExact` is false, change a tolerance,
or claim that a successful budget establishes geometric correctness.

The first implementation refuses a sketch with any declared loop or span. Loop
declarations are independent of the entity count and are not in `Revision`, so
accepting them would also require accounting for containment publication and sealing
each declaration. It also limits planes to fixed standard datums and explicit frames;
derived planes can evaluate parameter expressions outside this budget.

## Existing machinery and gap

`Sketch.ProfilesContext(ctx, ProfileBudget)` calls `buildProfilesAccounted` and
`geom.RegionsBounded`. They already pass cancellation and charge work, records and
estimated bytes during curved arrangement and publication. `CreateSketchContext` and
`SketchSceneBuilder` charge construction of ordinary points, lines, arcs and circles.
`ProfilesLinesBounded` is a separate narrower line-only path. Reuse the curved
arranger, its predicates and output rules. Keep all existing entry points and their
existing limits and behavior unchanged.

The existing curved call returns mutable profiles, not an immutable arrangement token.
`Sketch.UnionProfiles` re-runs unbounded `Profiles`, then performs unmetered interval
grouping, sorting and loop construction. A consumer that authenticates a profile by
calling `Profiles` or `UnionProfiles` repeats those unbounded operations. The current
scene builder has no reference-entity constructors. `Revision` is a finite fingerprint;
it also omits reference source and stale flags. Neither a matching revision nor caller
indices alone authenticates a snapshot. `ProfileBudget` reports estimated charged bytes,
not a hard process-memory cap.

## API and ownership

Add the following API names and error sentinels with the usual documented nil checks:

```go
func (s *Sketch) ProfileSnapshotContext(ctx context.Context, budget ProfileBudget) (*ProfileSnapshot, error)
func (p *ProfileSnapshot) Profiles(ctx context.Context, budget ProfileBudget) ([]*Profile, error)
func (p *ProfileSnapshot) Union(ctx context.Context, budget ProfileBudget, indices ...int) (*Profile, error)
func (p *ProfileSnapshot) Authenticate(ctx context.Context, budget ProfileBudget, candidate *Profile) (*Profile, error)
```

`ProfileSnapshot` is opaque and bound to one Sketch pointer and its captured scene.
It keeps private, immutable copies of the complete bounded publication and a sealed
description of the scene it read. Returned profiles and their slices are independent
copies; their `Entity` handles refer to the source sketch, as ordinary profiles do.
Each copy receives a private identity for this snapshot and its region or union selection.
That identity is not serialized or caller-constructible. `Profiles` returns regions in
the captured publication's order. `Union` indices are positions in that exact captured
list, never in a later call to `Profiles`. It sorts a private index copy and rejects
duplicates, out-of-range indices, invalid cells and fewer than two selected cells.

`Union` operates on the private captured cells, with the existing signed coverage,
endpoint, `TExact`, connectivity, hole and disconnected-region rules of
`Sketch.UnionProfiles`. The result names the sorted source indices and this snapshot.
It must not call unbounded `Profiles` or `UnionProfiles`. Refactor their common
interval and loop code to take an explicit cell publication and an optional meter;
the legacy call keeps its current behavior. A failure returns no profile and does not
change the snapshot or the sketch.

`Union` captures the selection after its first successful budget reservation. The
reservation callback may change the selection that is captured. Later callbacks cannot
change the selection used. `Authenticate` similarly captures the complete candidate
after its first successful reservation and compares that capture with the canonical
profile. Success means the captured candidate matched, even if later callbacks change
the caller's copy. Authentication reserves for at most 16,384 total candidate slice
elements, including hole headers and polyline points, before capture; larger candidates
are refused. Its initial reservation charges 262,144 work units, 16,385 records and
8 MiB, even for smaller candidates. Capture and comparison poll cancellation, and
invoke no budget callback while copying the candidate.

`Authenticate` checks the candidate's snapshot identity, source Sketch, current scene
seal, revision, source membership and reference state. Compare the candidate against
the private canonical region or a newly bounded union of the sealed indices. Compare
every observable field, nil/empty distinction, entity identity, boundary order,
direction, range, `Partial`, `TExact`, polyline coordinate, hole and selected index.
Check typed nil and foreign handles before reading geometry. Refuse a modified copy,
foreign profile, duplicate match, missing identity, invalid union or stale scene. Return
an independent copy of the canonical trusted profile, never a caller-owned object.
No consumer may replace this comparison with a length, hash or revision equality.

The snapshot seal stores the full scene state that affects arrangement and provenance:
the Sketch owner, plane and held frame, entity membership and instance identity,
entity kinds and construction flags, point membership and identity, point sharing,
exact binary64 coordinate and radius fields, arc endpoint and centre identities,
reference source and stale state, and each reference seal. Validate all fields and
reference membership before every method that publishes or authenticates. Reject
foreign or removed defining points. Charge and compare the state itself; a revision
fingerprint is only a fast reject. Add a non-wrapping scene generation that advances on
every successful reference refresh, stale-marking change and in-place JSON load, even
when a refresh writes the same value. Capture it in the seal; exhaustion refuses new
snapshots. A direct exported-field edit that is restored before observation is accepted
only if every identity, generation, reference seal and captured bit matches again.
Replacement entities do not match even when their coordinates do. Rewiring exported
entity fields is checked. Reference refresh, source or stale changes, marker loss, and
in-place JSON loading must not leave an accepted stale snapshot. The snapshot identity
is not serialized.

Reserve the bounded scan and its storage before the first scene-member scan. Capture
the scene without invoking caller code, charge the captured source strings, then capture
again and refuse a mismatch. The initial reservation precedes the snapshot: if its
callback changes the scene, the first capture sees the resulting state. Construct a
private sketch from the captured values and
arrange and union only that copy. Return the original entity handles by mapping them
back after the private operation; preserve the publication and junction witnesses.
Budget callbacks may change and restore the live sketch, but cannot change the geometry
read by the private arrangement. A final scene comparison refuses a persistent change.

Sketch does not support concurrent mutation during a snapshot operation. Detect a
change between the charged pre-scan and completed publication by comparing the full
seal again before returning; return a stale-scene error and no result. Snapshot methods
may be called concurrently only when the Sketch is not being mutated and the supplied
budget supports concurrent `Charge`; protect any private lazy state or avoid it. An
invalid concurrent mutation remains outside the data-race contract. Each method checks
its context during work; cancellation or a callback error returns that error unchanged
and no partial object. A failed callback does not publish a new profile or mutate an
existing snapshot.

## Bounded construction and accounting

Extend `SketchSceneBuilder` with charged reference point, line, arc and circle builders.
They use the existing reference constructors' ownership and arc-validity rules, retain
source strings and reference seals, and reserve variables, points, entities, seal entries
and bytes before allocating. Failure closes the builder and leaves the World unchanged.
The callback cannot retain a usable builder after return. Charge the reserved origin,
plane reference and source strings too. The ordinary builders retain their behavior.

Refactor `ProfilesContext` and `RegionsBounded` to share a configurable internal
limit object and their existing implementation. `ProfilesContext` keeps its current
`2^22` work, `2^16` records and `2^26` estimated-byte per-call ceilings. The new
snapshot class admits at most 64 entities, 128 points, 258 variables and 3072
densified segments, and has ceilings of
`2^25` work, `2^18` records and `2^26` estimated bytes per arrangement. Enforce the
actual scene limits rather than trusting a caller's count. The caller's `ProfileBudget`
may refuse earlier. These are ceilings, not a latency or peak-memory guarantee.

The snapshot arrangement charges explicit conservative estimates before the work and
storage those estimates name. Some slice reservations account for their full capacity;
growing those slices charges the replacement capacity. The charges do not count every
runtime allocation or prove a process-memory bound. The fixed admitted input, segment,
candidate and operation limits bound the class of work. The legacy bounded paths retain
their existing accounting.

Every public method accepts the caller's budget. The caller passes the same budget
instance to all construction, publication, selection and consumption phases of one
operation; the snapshot never creates a hidden replacement or resets that meter.
Different public operations may use different budgets. The implementation checks for
nil context and budget before work. Charge conservative estimates for the named
scans, copies, maps, arrangement operations and publication before that work. Use
overflow-checked addition and multiplication for calculated charges. Stop rather than
wrapping on an overflow. The charge is not an inventory of every runtime allocation.

For sorting, charge a proven comparison and temporary-storage upper bound before
calling a sort that cannot return an error, then poll cancellation in bounded chunks.
For other loops poll at least every 256 charged units. A callback may return any error;
preserve it, and make budget exhaustion sticky for the enclosing operation. Audit the
existing `RegionsBounded` path, including analytic prepass, broad-phase candidates,
split, graph building, extraction, publication and revision capture. The estimates
do not prove that every runtime allocation is charged. Do not run work in a goroutine
and return while it continues.

The bound is on charged work, records and conservative allocation estimates, not a
claim that Go's runtime uses at most those bytes. Measure peak resident memory under a
hard external limit for the real producer and representative adversarial local scenes.
Private tests also measure cumulative Go heap allocation for a 64-line, 128-point
scene and a 12-circle scene with 3072 segments. Each must stay below 64 MiB for the
tested operations. These measurements do not bound other scenes or peak process memory.
Do not expand the admitted class, loosen the geometry predicates or silently raise the
existing API's caps to make a consumer pass. A separate caller can select a lower limit.

## Consumer seam

A consumer first builds the reference scene with the bounded builder, then takes one
snapshot, classifies the snapshot's raw cells, and gives `Union` their indices. If it
splits edges for classification, its lineage must prove a one-to-one mapping back to
the raw snapshot indices. The consumer calls `Authenticate` on the selected profile
before reading its entity fields. It must propagate its own source-bound certificate;
Sketch's snapshot certifies only the scene and the profile it published, not a 3D
surface, carrier provenance or a displacement bound. Re-extrusion may use a fresh
operation meter but must re-authenticate the snapshot and the consumer's own bound.
Loss of the consumer's private attachment must not silently make its marked references
an ordinary exact input.

Decad's `agent-docs/boolean-source-replay-design.md` must describe Sketch's share of
the meter as charged estimates, rather than every allocation. Its 256 MiB per-call
figure limits charged storage, not actual allocation or peak memory. Any hard memory
limit needs a separate process-level limit and validation of the real consumer route.

## Validation

First run a real producer's output through bounded scene construction, snapshot,
selection, union, authentication and the real consuming extrusion. Check computed
geometry and that the consumer's bound survives. Record charged work, records and bytes,
actual elapsed time and externally capped peak memory. A fixture that writes an assumed
producer output is not this test. Until this end-to-end run uses the implemented API,
the design is not evidence that the stated ceilings admit the consumer.

In private Sketch tests, compare legacy and bounded regions for independent mixed
line/arc/circle scenes, holes, both directions and reference entities. Test selection
order, duplicates, invalid and disconnected unions, exact and inexact cut edges,
coincident carriers and the unchanged `TExact` semantics. Alter every public candidate
field, a polyline element, selected index, source entity, endpoint pointer, circle
radius, reference source and stale state. Test foreign owner, removed/recreated handle,
serialization, same-value reference refresh, changed-and-restored fields and the lack
of a concurrent mutation guarantee.
Inject cancellation and budget refusal at charged allocations and phases, including
sorting, union and authentication, and check no partial publication or leaked worker.
Test overflow and each internal and caller ceiling. Use the same meter through the real
consumer path, then demonstrate refusal with a smaller caller ceiling. Keep tests for
private code in the pinned private test repository.
