# Rational line snapshots and exact graphs

Navigation: input and seal → `Step 1: input API`; source identity and fill →
`Decad producer mapping and fill`; accounting and lifetime → `Meter, limits and
failure`; later graph contracts → `Step 2` through `Step 4`; acceptance → `Real
producer gates`.

Status: proposed design. No API in this document exists yet. Steps 1–4 below are
separate changes. Keep their results private and disable public dispatch until the
consumer and measurement gates in the Decad design pass. This design does not certify
the scratch graph, a 3D shell, or a body.

The owning integration design is Decad `agent-docs/exact-position-union-design.md`
at `f9555e9f3d`; its reviewed notes are in HQ
`.tmp/review-exact-union-design-2.md`. In a conflict, stop and reconcile the two
designs before implementation.

## Scope and existing code

The input is an ordered collection of sources. Each source contains ordered,
directed, closed line loops in one caller-supplied exact coordinate system. Each source
uses even-odd fill across its loops; direction is preserved as lineage but does not
change fill. The caller must authenticate the source, its coordinate system, placement,
closing paths and extents. Sketch authenticates only the copied line data and the
identity of records it creates. Unsupported or unproved topology is refused.

Sketch PR #339 was inspected at head `249089b1fff79764b74b051f1219fbda3dbf7a5d`
and merged as `906ff4c700b3e45854146454d9049298e35726d5`. Recheck the implementation
before extracting common code.

| Existing work | Reuse or dependency |
|---|---|
| #339 `ProfileSnapshotContext` and `Authenticate` | Reuse the pattern of private captured data, full equality, final validation and no partial result. Its snapshot captures a live Sketch with binary64 fields, refuses every declared loop and span, and does not accept rational endpoints. It cannot seal this input. |
| #339 `profileSnapshotMeter`, `ProfileBudget` and bounded scene builder | Reuse checked accounting and capture-before-callback ideas only after review. `ProfileBudget.Charge(work, records, bytes)` accumulates estimates and has no live-byte release, arithmetic-limb bound or common peak-memory reservation. It cannot by itself implement the meter below. |
| #339 arrangement and `Union` | Do not reuse their approximate carrier predicates, sampled segments, `TExact`, profile publication, or union as exact graph proof. They do not provide exact edge incidence or per-source membership. |
| #339 limits | Its 64 entities, 128 points, 258 variables, 3,072 sampled segments and per-arrangement `2^25` work, `2^18` records and `2^26` estimated bytes do not admit the observed 1,376 lines. Raising one limit is insufficient. |
| Scratch `exactlineproto` | Use as an illustration of candidate algorithms and tests only. It consumes floats, uses unmetered `math/big`, supports a connected case, and is not a certificate. |

Step 1 takes rational value records, not `*Sketch`, entities, or declared Sketch
loops. If common meter or capture code is extracted from #339, verify every rule
below; do not copy its limits or claim its snapshot certifies this scene. Existing
`Profiles`, `ProfileSnapshot`, and their uncounted behavior stay unchanged.

## Step 1: input API

The following Go signatures define the proposed boundary. All input slices and byte
slices are borrowed only during a call; callers must not mutate them until it returns.
Concurrent mutation is outside the API contract. The meter has no caller callbacks.
The supplied context can execute caller code when its `Err` method is called; its
implementation must not mutate input during a call. A context that reenters the same
operation receives `ErrBusy`.

```go
type Rational struct {
    Negative bool
    Numerator []byte   // unsigned big-endian magnitude
    Denominator []byte // unsigned big-endian magnitude
}
type RationalPoint struct { X, Y Rational }
type RationalLine struct { ID uint64; Start, End RationalPoint }
type RationalLoop struct { ID uint64; Lines []RationalLine }
type RationalSource struct { ID uint64; Loops []RationalLoop }
type RationalScene struct { Sources []RationalSource }

type ExactLimits struct { Work, Records, Bytes uint64 }
type ExactOperation struct { /* private */ }
type ExactReservation struct { /* private */ }
type RationalSnapshot struct { /* private */ }
type RationalLineInfo struct {
    SourceIndex, LoopIndex, LineIndex uint64
    SourceID, LoopID, LineID uint64
    Negative [4]bool
    NumLen, DenLen [4]uint32
}
func NewExactOperation(ctx context.Context, limits ExactLimits) (*ExactOperation, error)
func (o *ExactOperation) Charge(work, records uint64) error
func (o *ExactOperation) Reserve(bytes uint64) (*ExactReservation, error)
func (r *ExactReservation) Close() error
func (o *ExactOperation) Close() error
func (o *ExactOperation) NewRationalSnapshot(in RationalScene) (*RationalSnapshot, error)
func (s *RationalSnapshot) Authenticate(in RationalScene) error
func (s *RationalSnapshot) LineCount() (uint64, error)
func (s *RationalSnapshot) ReadLine(index uint64, dst []byte) (RationalLineInfo, error)
func (s *RationalSnapshot) Close() error
```

Names are reserved by this design. The actual implementation may organize these types
in a package owned by Sketch; it must preserve these semantics. A nil or typed-nil
context or receiver is invalid, except `Close` as specified below. Return an ordinary
error, never panic. No
constructor, accessor, or serialization of ordinary values creates a snapshot seal.
The disabled first implementation is `internal/exactline`: its names `Operation`,
`Limits`, `Scene`, `Point`, `Line`, `Loop`, `Source`, `Snapshot`, `LineInfo`,
`NewOperation` and `NewSnapshot` correspond to the design names above. It has no
public Union dispatch or ordinary Sketch profile conversion.

Numerator and denominator are unsigned magnitudes, without leading zero bytes; zero
numerator is an empty slice, has `Negative=false`, and has denominator `{1}`. A
denominator is nonempty and nonzero. Nonzero fractions may be unreduced; reduce them
by exact GCD during capture and store a positive denominator. The same rational value
therefore has one sealed representation. Reject malformed encodings, negative zero,
oversize values and denominator zero. Float conversion is caller work: represent a
finite float by its exact dyadic rational, including subnormals; reject infinities and
NaNs. Neither rounded coordinates nor approximate equality authenticate an input.

There must be at least one source, one loop per source and three lines per loop.
Source IDs are unique within the scene; loop IDs are unique within their source;
line IDs are unique within their source, including across loops. Zero is a valid ID.
Preserve source, loop and line ordering, every ID and directed start/end. Reject a
zero-length line or an end unequal to the next start, including the closing pair.
This validates ordered closure, not simplicity, nonzero area, source provenance or a
valid solid. Step 1 must not assert those later properties. Even-odd fill is part of
the seal. A closing path is an ordinary explicitly identified line; no implicit line
is added. Missing, extra, reversed or reordered records fail authentication.

The consumer must provide every actual source line and closing path. IDs are caller
labels, not proof of producer identity. `Authenticate` compares the entire normalized
ordered input and every label and endpoint with the sealed copy. It returns nil only
for exact equality. It rejects foreign, closed or invalid snapshots and invalid input;
an equality result does not certify an upstream live source or the future graph.
`LineCount` counts lines in source/loop/line order. `ReadLine` copies one canonical
line into caller-provided `dst`: four coordinates in order start X, start Y, end X,
end Y, each as numerator bytes then denominator bytes. `RationalLineInfo` gives the
indices, IDs, signs and byte lengths. A short buffer returns the required lengths and
an error without changing `dst`. It returns no slice backed by snapshot storage. The
caller allocates and accounts for `dst`; copied data cannot mint a seal. Exact input
comparison uses `Authenticate`, including complete order, not a caller hash or a
rounded reconstruction.

Perform a bounded, allocation-free preflight over the input. Check every nested slice
length and every numerator and denominator byte length against the input ceilings,
compute checked totals, and charge each bounded scan before reading that portion.
Without invoking callbacks, reserve the calculated capture capacities, then copy the
entire input while polling cancellation; check lengths again as each slice is copied.
The caller keeps input unchanged through return, so preflight and copy see one value.
After copy, normalize and compare only the private capture. `Authenticate` uses the
same protocol and accounts for its own temporary capture. Charge actual records and
bytes copied, plus documented conservative bounds for operations whose exact work
cannot be observed. Do not charge a fixed maximum for a small scene. A small scene
that fits its actual charges can pass under a small budget. The meter calls no caller
code; a context method can reenter and is rejected by the operation's entry guard.

For each capture, let `S`, `L` and `E` be the checked source, loop and line counts,
and `B` the sum of the eight magnitude lengths per line. Reserve
`128 + 32*S + 32*L + 192*E + B` logical bytes for the raw capture, with checked
arithmetic. Charge one work unit for each source, loop and line inspected during
preflight, then charge `S + L + E` work and records and `B` work for the copy. These
are accounting units and need not equal Go object sizes. Reserve normalization and
canonical-output storage separately before allocating them. A refusal at any point
releases the raw capture reservation. The constructor transfers its canonical
reservation to the snapshot; authentication releases all its capture reservations.

The seal is an unexported, process-local object identity with private canonical content,
not a hash, revision number, pointer supplied by the caller, or serialized token.
Every derived handle includes that identity and a private generation. `Close` marks
the identity closed and makes all descendant handles invalid. Each future graph or
selection owns a separately closable reference to shared retained storage. Release its
logical storage reservation exactly once, when the snapshot and all descendants have
closed; closing the snapshot alone cannot release storage held by a descendant. A new
identical snapshot is a different identity. Do not reuse IDs across snapshots. Snapshot
content is immutable: there is no live Sketch revision to
observe. Decad separately revalidates its real producer seals and document revisions
under its publication lock, even after successful equality. Export or import cannot
restore the private seal.

## Decad producer mapping and fill

The first Decad adapter admits only direct prism producers with one hole-free,
closed, simple whole-line outer loop and zero unproved section or placement error.
Sketch can store multiple even-odd loops, but that storage is not permission for
Decad to admit holes, nested loops, self-intersections, unknown closing paths,
partial lines or curved segments. Refuse them until a separate source-denotation
proof covers their actual semantics. A Sketch input passing closure does not prove
that a producer satisfies this narrower class.

At operation start Decad freezes the ordered operand list and binds each ordinal to
the live document, producer identity, revision, transform, section record and extent.
Reject duplicate producer identities. Source ID is the zero-based ordinal in that
frozen list, loop ID is zero, and line ID is its zero-based index after canonical
rotation below. The table is private to this operation. A fresh derivation looks up
the same original producer identity in that table, revalidates its revision and uses
the stored operand ordinal; it must not assign IDs from a newly enumerated body list.
An identical source from a different producer does not authenticate that producer.

For each producer, derive the actual outer directed whole-line loop and its actual
Section loop independently in the exact common frame. Compare all directed endpoints
allowing a cyclic rotation, never a reversal or added segment. Reject gaps and any
extra, missing, altered or unknown closing path. Normalize rationals, then choose as
index zero the lexicographically least cyclic sequence of directed endpoint pairs
using exact rational comparisons, without reversing direction. Reject a tied minimum
rotation; do not choose by memory address or map iteration. Assign line IDs after this
rotation. The same rules apply on every fresh derivation. The empty set of closing
paths is itself checked; future support for an explicit closing path needs a stable
producer identity for it and a separate reviewed admission rule.

Decad must prove that the authenticated prism payload denotes exactly the planar
interior of that simple loop over the authenticated extent and placement. For a
simple closed hole-free polygon, that interior is its even-odd region; an invertible
exact affine frame map preserves membership. This mathematical implication does not
prove that Decad's producer payload has that denotation. The adapter must verify the
actual producer contract, exact closure and simplicity, frame invertibility, and zero
unaccounted displacement; if any proof is unavailable, refuse. In particular, a
`Valid` flag, a rounded Section, an area match or equality of two line lists alone is
not the denotation proof. Revalidate the live producer table under the publication
lock. The snapshot authenticates only its input equality and never the table itself.

The dated scratch audit `decad/.worktrees/test-rational-slab/.tmp/source-scene-exact-audit.log`
found five hole-free outer loops of 448, 232, 16, 448 and 232 lines. Its
`ScratchCompareSource` allows cyclic shifts and rejects junction closing paths; its
scene tags use `(Region, Segment)` indices from Section records. Those observations
do not establish producer identity binding, the new canonical IDs, exact transformed
coordinates or general fill semantics. The implementation gate below must establish
them on the actual source producer and refuse a source when the proof is absent.

## Meter, limits and failure

One concrete `ExactOperation` owns the context, counters, limits and identity for the
producer, snapshot, graph, selections and Decad consumers. Methods on a snapshot use
the operation that created it; they do not accept another meter. Graph and selection
constructors likewise take their bound parent, and reject foreign IDs or parents.
No snapshot or descendant can move to another operation. An operation is single-use
and cannot be reset. All participating Sketch and Decad code must charge this same
object; caller code can violate its accounting contract, so this is not a security
boundary against a dishonest caller. The initial implementation is single-threaded.

`Charge` consumes cumulative work and records. `Reserve` checks and increments the
logical live-byte counter and returns a token bound to that operation; token `Close`
releases it once. Checked arithmetic refuses overflow. The operation has no callbacks.
Use a nonblocking atomic entry guard: concurrent or reentrant entry returns `ErrBusy`
without changing the operation. Internal helpers use the already-acquired guard rather
than reentering public methods. Callers serialize all calls, including `Close`; this
also makes a simultaneous close/read return `ErrBusy` rather than racing. Cancellation
or exhaustion is sticky for new work; cleanup remains available and never charges.
`ExactOperation.Close` returns `ErrBusy` while a method runs, and `ErrOutstanding`
while any snapshot, descendant or external reservation is open. After all close, it
marks the operation closed; repeated close returns nil. A nil operation close also
returns nil. Snapshot and reservation close are nil-safe and idempotent, return
`ErrBusy` without cleanup on concurrent entry, perform cleanup even after cancellation
or exhaustion, and release exactly once. Retained descendants must close before
operation close. On final release, clear implementation-owned references to the
covered storage; this releases its logical reservation without asserting GC or RSS
reclamation. Each `ExactLimits` field must be positive; enforce the smaller of that
field and the corresponding internal trial ceiling.
Closed handles return `ErrClosed`; foreign IDs return `ErrForeignHandle`. A new
operation cannot authenticate, consume or release another operation's objects.

Count a record for each source, loop, line, point, event, incidence, half-edge, cycle,
face, selection and retained or temporary list slot created. Charge scans, copy bytes,
comparisons and fixed-width 32-bit limb work. Before allocating implementation-owned
backing arrays and explicitly declared temporary storage, reserve their documented
logical capacities, including both old and new arrays during growth. Define a fixed
per-record logical size for headers and map entries, or use explicitly sized arrays;
enumerate every such site and its formula in the implementation. Release on every
failure and when the implementation relinquishes the corresponding storage. These
reservations bound only the declared logical accounting domain, not actual Go heap,
stack, allocator, runtime, library, callback, caller-owned or process memory. Caller
buffers and retained aliases are outside that domain and the caller accounts for them
separately; a `ReadLine` buffer never aliases snapshot storage. A caller may use a
separate reservation token for its own declared storage, but closing it is not proof
that Go reclaimed its memory. Use an external hard memory cap and measure aggregate
peak memory on the real producer. The Decad shared meter combines these logical
reservations across participating components; it does not turn them into an RSS bound.

Use explicit 32-bit limb arrays. Implement schoolbook multiply as resumable inner loops,
bitwise shift/subtract long division as resumable limb loops, and Euclidean GCD over
that division. Size-check and reserve worst-case intermediate arrays before each
operation. Charge each chunk before executing at most 256 limb steps, then poll context;
carry loop state between chunks. Use iterative merge sort with bounded scratch and a
resumable exact comparator; its cross-products use the same arithmetic. Copy and scan
loops also poll at least every 256 records or bytes. No unbounded `math/big` or sort
call may sit between polls. Charge exact observed chunks, or a proved conservative
bound before the chunk. Enumerate and charge every pair tested, rejected box, event,
retry and output. Prove these loops' bounds and test cancellation within maximum-size
multiply, division, GCD and sort before claiming the polling interval.

Step 1 uses fixed 4,096-bit integer arrays, binary GCD and exact binary long division
to reduce input fractions. It does not multiply or sort rationals. Steps 2–4 must add
the separately charged multiplication, comparison and sorting operations and their
larger intermediate limit before using them. The operation itself reserves 128 logical
bytes; each caller reservation token reserves 32 logical bytes in addition to the
caller's requested amount.

These are **private trial ceilings**, not measured defaults or promises of successful
admission. Enforce both the per-call ceilings and any smaller caller limits. Their purpose
is to make a first implementation bounded while collecting the evidence needed for a
reviewed public class. Hitting any ceiling returns `ErrProfileBudgetExceeded`, without
partial publication or fallback.

| Quantity | Trial ceiling |
|---|---:|
| Sources / loops / directed lines per scene | 256 / 8,192 / 32,768 |
| Input numerator or denominator magnitude | 4,096 bits each before reduction |
| Intermediate numerator or denominator magnitude | 65,536 bits each, including unreduced intermediates |
| Cumulative work / created records per operation | `2^34` / `2^24` |
| Simultaneous reserved bytes per operation | `2^29` |
| Workers | 1 |

Charge at least one unit per copied input byte and per scanned record. Preflight
checks and charges each bounded chunk before reading it, with no allocation. Reserve
the calculated input capacity before copy; charge copied records and bytes before each
copy chunk. No fixed worst-case capture charge applies. Reserve and charge comparison,
normalization and output separately. Keep enough shared-budget headroom for the actual
upstream producer, both captures and subsequent graph and consumer work.

These ceilings are not evidence that the five-source case fits or that worst-case
latency is acceptable. A caller-defined context method can itself block, so polling
frequency is not a hard wall-clock cancellation bound. Before public enablement measure
the real producer and independent
large, all-crossing, collinear, many-way, nested and large-integer cases, including
counts, elapsed time, peak aggregate memory and cancellation latency. Choose and test
public defaults and maximums from those measurements. A trial failure blocks expansion;
it does not authorize silently increasing limits or dropping geometry.
There is no measured five-source shared budget yet. Before approving the trial limits
for the step 1 implementation, record the real producer's retained upstream logical
bytes, construction and fresh authentication work, records and peak logical bytes,
and the remaining allowance for graph and consumer phases. Run the real producer with
that one proposed budget and show the actual headroom; do not use scratch RSS as a
substitute. If downstream implementations are unavailable, mark their headroom as an
unmeasured gate and do not claim the complete route fits.

Return `ctx.Err()` on cancellation and `ErrProfileBudgetExceeded` on an operation
limit, internal ceiling or arithmetic overflow. The first such failure is sticky;
later work returns that first error, even if cancellation occurs later. At each check,
test context before charging, so already-observed cancellation wins over a limit at
that check. Invalid input, stale handles and unsupported geometry return their documented
errors without poisoning the operation. Busy and cleanup errors do not poison it.
Check cancellation before publication and under the final consumer publication lock.
No failure publishes a snapshot, graph, selection or partial downstream object.

## Step 2: subdivision and incidence

Consume the sealed snapshot, never a reconstructed float scene. For each closed pair
of source segments, use exact bounding boxes and determinants. Record every proper
crossing, endpoint contact, multiway event and endpoint of every collinear overlap.
Sort and deduplicate exact source parameters, including 0 and 1, then split each line
into nonzero atomic spans. Coalesce spans only when their exact unordered endpoint
pairs are equal. Carry all `(source ID, loop ID, line ID, t0, t1, direction)`
incidences, including repeated uses; `t0 < t1` is measured in the original directed
line and direction states agreement with the canonical graph edge. Publish immutable
exact coordinates and rational intervals with snapshot-bound point and edge IDs.

IDs are unique within the graph, stable for its lifetime, and opaque outside it.
Neither insertion order nor a different snapshot grants the same identity. Distinct
exact points remain distinct even when they round to the same float. A foreign or closed
snapshot, unknown ID, exhausted arithmetic or unhandled event refuses. Independent
pair enumeration and exact point-on-segment tests must verify candidate completeness,
not just Euler counts. No approximate `Profiles` publication is a graph consumer.

## Step 3: face walks

Use exact half-plane and determinant comparisons to order outgoing ports. Walk the
clockwise predecessor of each twin to follow the face on its left. Associate every
half-edge with exactly one walk and check twin, incidence and closure. Compute exact
signed areas without an area floor. Group boundary cycles into bounded faces and one
unbounded face using exact containment, including supported disconnected components,
nesting and holes. An exterior may have multiple boundary cycles. Publish exact area,
oriented boundary walks and left/right face adjacency bound to the same graph.

Prove the cycle-grouping and containment rules for the supported class. Refuse
zero-area walks, ambiguous containment, isolated point contacts or nonmanifold
arrangements until their meaning and downstream shell admission are proved. A nested
component is not automatically an independent exterior. Do not infer topology from
rounded coordinates, signed area alone or Euler's formula alone.

## Step 4: membership and selection

For each source, apply its sealed even-odd fill rule across all its loops. Starting
with the unbounded face outside every source, propagate parity across an edge using the
number of that source's incidences modulo two. Reconcile all paths and disconnected
components using exact containment; reject any inconsistency or unsupported contact.
Publish an immutable membership vector per face and a graph-bound selection of bounded
face IDs. Reject duplicate, foreign, stale and exterior IDs; the empty selection is
valid and selects no cells. Selection by active source set includes a cell exactly
when any active source contains it. Preserve exact boundaries and adjacency; derive
selected boundaries only from selected/unselected face adjacency. Refuse branched or
otherwise unsupported selection boundaries rather than manufacture ordinary profiles.
The seal covers the source snapshot, graph identity, membership and selected IDs.
Only the producing graph can authenticate its selection; a copied list of IDs is not
a sealed selection.

## Real producer gates

For each step, first run the smallest actual producer through its named actual consumer.
If it fails, stop expansion and report the blocker, repair scope and cost. Then run the
actual five-source Decad producer. A hand-written input, an echo of the record, or a
diagnostic that bypasses the named consumer does not pass. Keep a private prerequisite
disabled while its next consumer is absent; each later step runs the pending gates.

| Step | Producer and actual consumer | Independent check and pending gate |
|---|---|---|
| 1 | Build all five actual direct Extrudes and their real authenticated whole-line records. Derive their exact common-frame endpoints and actual closing paths, feed those records to `NewRationalSnapshot`, then pass a fresh derivation to `Authenticate`. | Compare original, Section and snapshot lines, source bindings, canonical IDs and closure exactly. Independently verify the accepted source's occupied region and the fill proof. Test cyclic rotations, source reorder/replacement, reversal, holes, nesting, unknown closing paths and all unsupported-source refusals. Change, omit and add records; mutate caller buffers; test a non-dyadic transformed coordinate and rounded replacement; inject exhaustion and cancellation. The actual subdivision consumer is pending on step 2. |
| 2 | Feed the actual step 1 snapshot to the real subdivision implementation. | Independently enumerate all candidate contacts and exact split positions, overlaps and source incidences for the five-source scene. The actual face-walk consumer is pending on step 3. |
| 3 | Feed step 2's real subdivision to the real face-walk implementation. | Independently check exact areas, contacts and interior points on the five-source scene; include disconnected nesting and refusal cases. The membership consumer is pending on step 4. |
| 4 | Feed step 3's real face graph and original incidences to the real membership and selection implementation. | Independently classify an exact interior point of each real cell against all five sources and compare area sums; test overlaps, nesting, foreign/stale IDs and refusals. Decad's actual selected-interval consumer is pending on Decad step 5. |

The earlier scratch audit observed 1,376 lines, 1,390 points, 1,416 atomic edges and
27 bounded cycles. Those counts are dated diagnostic observations, not acceptance
constants or proof. Real input must pass through the APIs above and the independent
checks. Add focused tests for malformed and unreduced rationals, every limit boundary,
cancellation, arithmetic overflow, reversed overlaps, near-coincident carriers, float
collisions and equivalent source permutations. Test a small triangle under a small
actual budget and the actual producer under its measured shared budget. Inject refusal
at each logical allocation and verify cleanup and releases. Test `ReadLine` output
alias retention after close and prove it cannot mutate the snapshot. Test foreign
operation and ID use, concurrent entry and context reentry, cancellation precedence,
sticky exhaustion, nil and repeated closes, descendants closed in different orders,
and exactly-once reservation release. Concurrency tests include simultaneous reads
and close/read entry and require one to return `ErrBusy` without a data race.

The owner decision `hq/decisions/2026-12-05-uncounted-path-cost.md` applies whenever
a PR adds counting to a path also run without counting. Benchmark the real uncounted
producer before and after in ns/op and allocs/op, add no allocations on that path,
perform sizing only for counted calls, and report remaining cost, including necessary
correctness work. The new exact-only path always counts; changes to shared legacy code
still require these benchmarks.
