# Diagnostics and verification — `solver.go`, `diagnose.go`, `verify.go`, `probe.go`, `enclose.go`

Detail moved out of CLAUDE.md's architecture table. Read before touching rank/DOF analysis, the conflict/redundancy passes, `Verify`'s report or trust verdict, or the ambiguity probe.

## Question router

| Your question | Section |
|---|---|
| What happens on non-finite geometry? | The three primitives that carry the non-finite screen |
| Does `Verify` rebuild the Jacobian for every analysis it runs? | `Verify` builds its Jacobian once |
| Why does `DOF` return the total variable count? | `DOF` answers with maximum ignorance |
| Why do `FreePoints`/`Diagnose` name everything? | Maximum-ignorance answers for the bare reads |
| What gates `Trustworthy()`? | The trust verdict has one definition and two shapes |
| Why doesn't an invalid chain fail the verdict? | `Chains`/`InvalidChains` are reported, never asserted |
| Which report fields are not verdicts? | `Check` asserts only conditions `Verify` evaluated |
| Why does a per-handle read answer false? | The two per-handle reads |
| Why does `CheckConstraint` refuse a candidate? | `diagnose.go` — overview and the `CheckConstraint` screens |
| Why does the probe refuse or return NaN? | `probe.go` — the ambiguity probe |
| When does the solver skip residual rows while building its Jacobian? | `jacobian.go` — the local residual Jacobian |
| What does `Enclose` claim, and what may change it? | `enclose.go` — the certified enclosure |
| When does `Enclose` return `*FoldError`? | `enclose.go` — the certified enclosure → Fold certificate rules |

Navigation only — the sections below are the authority.

## `solver.go` — solver, Jacobian, rank analysis

### Overview

Levenberg–Marquardt solver, numerical Jacobian, DOF/redundancy (rank) analysis.

### `rank`/`committedRankAnalysis` carry the non-finite screen

**`Sketch.rank`/`Sketch.committedRankAnalysis` are one of the THREE primitives
that CARRY the non-finite screen in a second return** (see the `verify.go` row):
the analysis is not run and `ok` is false when `hasNonFiniteVars` holds, so a
reader cannot take a rank built from a poisoned Jacobian without writing the
refusal down.

### `Solve` reports DOF/Redundant as the -1 sentinel

**`Solve` translates that into `Result.DOF`/`Result.Redundant` =
`-1`, the not-computed sentinel a cancelled solve already uses, with a NIL
error** — `Converged`, `Residual` and `Iterations` still report what the solver
measured, since they are the solver's own account of the rows it evaluated and
not a verdict built from the Jacobian. A caller gating on `res.DOF == 0 &&
res.Converged` must therefore read `-1` as a refusal, not as a small number.

### The zero-row branch asks the screen directly

**The zero-ROW branch (`mh == 0`) asks the screen DIRECTLY**, because no rank
pass runs there to carry it and the FREE-variable count it would report
collapses to 0 on an all-grounded sketch — the same two-branch shape `DOF` uses.

### `DOF` answers with maximum ignorance

**`DOF` has no error return and so cannot refuse on
non-finite geometry** (a NaN/Inf point coordinate, entity shape variable,
dimension target, or constraint-owned auxiliary variable — see `non_finite.go`,
the `verify.go` row): its rank pass otherwise depends on the partial-pivot
elimination in `rankAnalysisOfMatrix`, which reads a non-finite pivot two
different ways depending on where it lands — never selected (an undercount,
since `v > best` is false against a NaN best) or, once selected, never rejected
either (an overcount, since `best < rankZeroTol` is equally false against a NaN
best) — so no rank it produces is trustworthy in either direction. `DOF` instead
answers with a documented MAXIMUM-IGNORANCE value — the sketch's TOTAL variable
count (`len(s.vars)`), grounded variables INCLUDED, as if neither a constraint
nor a `Fix` had ever been applied — the one direction a caller gating on
`DOF()==0` can never read as falsely fully-constrained; `Sketch.Verify` is the
call that reports the condition itself.

### The free-variable count is not that value

**The FREE-variable count is NOT that
value**: `freeVars` filters on `fixed`, so on an all-grounded sketch it is empty
and the count collapses onto exactly 0 — the reading that says fully constrained
— on exactly the fixture the screen exists for (a line with both endpoints
`Fix`ed beside a `Fix`ed stray point at `(NaN, NaN)`). `Fix` IS a constraint, so
a value that credits it is not maximum ignorance. The total count cannot
collapse that way — every sketch owns an origin contributing two variables — and
it stays a non-negative count inside `DOF`'s documented domain, which a `-1`
sentinel would not: a caller writing `if DOF() > 0 { warn }` reads `-1` as no
warning, the blessing direction again.
`FreePoints`/`Diagnose`/`RedundantConstraints` (`diagnose.go`, `solver_rank.go`) take
the same stance; `Sketch.CheckConstraint` (`diagnose.go`) and `Sketch.Verify`
(`verify.go`) instead refuse outright, since both have an error return / a
report field to record the skip on.

### `pivotAbs` — the one hard stop in both elimination loops

**`pivotAbs` is the ONE hard stop shared by
BOTH elimination loops that decide the rank/DOF/free-point verdicts** —
`rankAnalysisOfMatrix` here and `Sketch.movableVars` (`diagnose.go`) — DEFENCE
IN DEPTH behind `nonFiniteVars` screening the geometry before either loop is
ever reached from a public entry point: it reports 0 for a NaN/Inf matrix entry,
so such an entry reads as the worst possible pivot candidate on both comparisons
a plain `math.Abs` would get backwards, rather than making the result of an
already-poisoned matrix meaningful.

### The LM workspace is pooled, and every buffer is overwritten before it is read

`Sketch.lm` takes its `lmWorkspace` from `lmPool`. Reuse is sound only because
each buffer is either cleared or written whole before anything reads it: `J` by
`jacobianLocalInto` (clears) or `jacobianInto` (writes every entry), `JT` by
`transposeInto`, `A` and `g` by the normal-equation kernels, `M` row by row
before each elimination. A new buffer in the workspace MUST keep that property.

`eliminateInto` is `solveLinearInto` without the copy-in, so `lm` builds its
damped matrix straight into `M`. Its zero-multiplier shortcut applies the
negative-zero guard to the matrix part only; the right-hand side column is
updated for every row exactly as the plain update would
(`TestSolveLinearEliminationRightHandSideSpecials`).

### `Verify`'s matrices are pooled

`Verify`'s shared `committedJacobian` keeps its matrix in a `matrixScratch` that
the call releases with `cj.release()`, and `rankAnalysisOn`/`movableVarsOn`
eliminate on a `cloneMatrixScratch` copy. `scaledJacobianFill` overwrites every
entry of the matrix it is given, so a pooled one needs no clearing. NEVER read a
pooled matrix after releasing it.

## `jacobian.go` — the local residual Jacobian

### Overview

`Sketch.jacobianInto` (`solver.go`) is the DEFINITION of the numerical
Jacobian: per free variable it perturbs that variable and reevaluates the whole
residual vector twice. `jacobian.go` holds the optimization of that definition —
a `residualPlan` recording which rows each committed constraint owns and which
constraints each variable reaches, and `Sketch.jacobianLocalInto`, which
reevaluates only the affected constraints per variable and leaves every other
entry cleared.

### The result is bit-identical, and the plan refuses where it cannot be

A row whose constraint does not read the perturbed variable is computed from
identical inputs by identical code at both perturbations, so its difference is
`+0` and the dense pass's `+0 * inv` is `+0` — exactly what the cleared entry
holds. **That argument needs the unaffected rows to be FINITE**, so
`jacobianLocalInto` scans the caller's base residual vector first and refuses
the whole call on a NaN or infinity: there the dense pass computes `∞ − ∞` or
`NaN − NaN` for every column, and clearing would replace a NaN a structurally
independent row genuinely produces. It also refuses when a free variable's
`1/(2h)` is not finite (a NaN variable, even one no constraint reads), because
the dense pass writes `0 * NaN` into that whole column. Every other refusal is whole-call too — an
unclassified dependency set, a row count that moved, a row vector the plan does
not describe — and each falls through to the dense build, so **the mode selects
an optimization, never a different result**.

### The dependency inventory has no table of its own

`Sketch.constraintVarIndices` is assembled from the definitions that already own
each half of the question — `constraintRefs` (`removal.go`) for the operands,
`entityPoints`/`entityShapeVars` (`sketch.go`) for what an entity operand owns,
`auxVars` (`non_finite.go`) for the constraint's own unknowns. It **refuses**
rather than guesses on a constraint `constraintRefs` does not list (the shape a
new constraint type added without its removal.go case takes — an empty
dependency set would zero every entry of a real row), on an operand this sketch
does not own, and on auxiliary variables another sketch allocated.
`jacobian_inventory_test.go` carries the checked-in inventory of all 57 kinds,
anchored against `constraint*.go`'s constructor list, and — the load-bearing half
— pins that perturbing any variable a kind does NOT name leaves its residual
rows bit-identical.

### `scaledJacobianMode` applies the same plan to the committed matrix

**`committedScaledJacobian` passes `localJacobian` to `scaledJacobianMode`**, so
the shared Verify matrix reevaluates only the constraints each variable reaches.
`scaledJacobianLocal` (`jacobian.go`) is bit-identical to the dense pass and
refuses to the dense pass on a non-finite base residual, a non-finite row scale,
a column scale or step that is not finite and positive, a row count that moved,
or any `extraPos` (the `CheckConstraint` candidate path stays dense). NEVER pass
`localJacobian` with an `eval` other than `Sketch.residuals`.
`TestScaledJacobianLocalIsBitIdentical` pins the equality over `jacFixtures`.

### The mode is passed by the call site, never inferred

A plan describes `residuals()` and nothing else, so `Sketch.lm` takes an
explicit `jacobianMode`: `Sketch.Solve`'s polish phase and
`Sketch.probeConfigurations` pass `localJacobian`, the goal-augmented phase
passes `denseJacobian`. Recognizing the evaluator by comparing Go function
values is neither legal nor reliable, so it is not attempted; the row-count
check is the second line of defence behind the call site's statement.

### The plan is per-call state

It is built inside one `lm` call, past the termination checks beside
`lmWorkspace.alloc` so an already-converged solve pays nothing, and it is never
stored on the `Sketch` and never reused across public calls — the same rule
`committedJacobian` (`conditioning.go`) follows. Its cost scales with the
CONSTRAINT count while the dense pass's scales with rows × free variables, so
the build is kept allocation-lean: every buffer is sized once, the
per-constraint variable list is sorted and deduplicated in place, and the
occurrence counts double as the fill cursors.

## `diagnose.go` — constraint diagnostics

### Overview and the `CheckConstraint` screens

Constraint diagnostics: `conflictAnalysis` (the shared dependency pass behind
`RedundantConstraints`/`Diagnose`/`Verify`), `Diagnose` (redundant vs
conflicting), `ConflictSet` (a conflicting constraint + the earlier ones it
fights), `CheckConstraint` (pre-commit over-constraint rejection; also the one
place a candidate is screened for ownership and refused with `ErrForeignHandle`,
since probing it would rebind another sketch's constraint — see the aux-var note
under "The parameter model" — and, before that screen even runs, the place a
candidate is screened for CORRUPTION and refused with `ErrCorruptHandle`:
`corruptConstraint` (`parameters.go`, beside `foreignConstraint`) catches a nil
candidate, a typed-nil one (`reflect.ValueOf(c).IsNil()` — the sealed
`Constraint` interface carries no `isNil` method the way `Entity` does, so this
is the one reflection call in the package's production code), and a live one
holding a nil point or entity operand (the same `p == nil`/`isNilEntity` pair
`scanReferenceIntegrity` uses, so the screen cannot diverge from what `Verify`
reports). It runs FIRST because `foreignConstraint` itself dereferences the
candidate through `constraintRefs`, so a foreign-handle screen ahead of it would
panic on exactly the input it exists to catch. Corruption gets its OWN sentinel
because the two defects are INDEPENDENT, never because a corrupt candidate is
always owned: `NewDistance(localPoint, nil, 5)` names only owned geometry, so
`ErrForeignHandle` would be a false statement about it, while
`NewDistance(foreignPoint, nil, 5)` carries BOTH defects and the corrupt screen
— running first — reports it corrupt without ever evaluating the foreign one. So
the single error names the defect that makes the candidate UNREADABLE, never a
claim that it is the only defect the candidate has; re-checking the rebuilt
candidate is what surfaces the ownership one, and `Verify` reports the committed
constraint's foreign handle on its own account (`ForeignHandles`,
`ErrForeignHandle`), so nothing is lost downstream. A caller waiving
`ErrForeignHandle` must not thereby waive a candidate the sketch cannot read at
all, which is the second reason for the split sentinel; `AddConstraint` mirrors
the same split, DROPPING a nil/typed-nil candidate outright (nothing to report)
while still COMMITTING a live candidate with a nil operand, skipping only its
`resolveUnit`/`allocVars` hooks, so `Verify` stays loud about it via
`ErrVerificationIncomplete` — see `constraint_nil_screen_test.go`;
`CheckConstraint` refuses the same way, wrapping `ErrNonFiniteGeometry` before
ever probing the candidate, when the CANDIDATE's own target is non-finite, or
when THIS sketch's own geometry — independent of the candidate — already holds a
non-finite point coordinate, entity shape variable, dimension target, or
constraint-owned auxiliary variable (`Sketch.nonFiniteVars`, `non_finite.go`):
the probe's rank pass runs the same partial-pivot comparisons
`rankAnalysisOfMatrix` (`solver_rank.go`) does, so a non-finite pivot can rank a
genuine duplicate's row as independent and accept it. The CANDIDATE screen
closes a second, independent false-accept: a `NewDistance(a, b, NaN)` on a
constraint-free sketch passes the probe, since the candidate's own NaN row is
neither correctly selected nor correctly rejected by a plain partial-pivot
comparison — a false bless of a sketch that has no constraints for it to depend
on, with nothing in THIS sketch's geometry poisoned at all. **Both screens sit
BELOW the driven-dimension shortcut and ABOVE the probe**, which is the one
ordering that makes them a statement about a verdict the geometry can reach: the
shortcut returns before `allocVars`, `c.residual` and both `rankAnalysisOf`
calls, and `residuals()` skips a driven dimension, so a driven candidate
contributes no row, is never ranked, and has no verdict for a poisoned pivot to
corrupt — refusing it would report a defect on an answer nothing computed. The
corrupt, foreign-refs and foreign-allocation screens all stay ABOVE the driven
shortcut, and so above both non-finite screens, since those defects are
properties of the candidate itself and hold whatever it drives: a driven
candidate is still refused for them, and a candidate the sketch cannot read or
does not own is named as such rather than reported non-finite.
`TestCheckConstraintDrivenCandidateSkipsNonFiniteScreen`
(`nurbs_non_finite_test.go`) pins both halves: the driven candidate passes and
the same candidate left driving is still refused),
`FreePoints`/`Point.IsFullyConstrained` (per-point free-DOF attribution) +
`Sketch.EntityIsFullyConstrained` (per-entity: an entity is free when any
defining-point coord OR any intrinsic shape var — whichever ones
`entityShapeVars` in `sketch.go` reports for that type, none for a line, an arc
or the spline families — is in the null-space support). Design in
`docs/diagnostics-design.md`.

### Maximum-ignorance answers for the bare reads

**`FreePoints`, `Diagnose` and
`RedundantConstraints` (`solver_rank.go`) have no error return and so cannot refuse;
on non-finite geometry each answers with a documented MAXIMUM-IGNORANCE value
rather than one computed from a poisoned Jacobian, and the three agree with
`DOF` and with each other.** `FreePoints` reports EVERY point of the sketch,
grounded ones included — mirroring `DOF`'s total variable count (`solver_rank.go`)
exactly — rather than the null-space support `movableVars` would otherwise
compute. Excluding the grounded points is NOT that value, for the same reason
the free-variable count is not `DOF`'s: it collapses to EMPTY on an all-grounded
sketch, the reading a caller gating on `len(FreePoints())==0` takes as fully
constrained, on exactly the fixture the screen exists for. The sketch's own
origin stays excluded, as it is on the analysed path — it is not in `s.points`,
and no public call can move it. `Diagnose` reports EVERY constraint the
dependency analysis could ever flag (`unprovenConstraints`, mirroring
`residuals()`'s iteration so driven dimensions — which contribute no row and so
can never be flagged — are skipped) as `Conflicting`, with `Redundant` empty,
and `RedundantConstraints` returns that same set so the flat list and the
partition `Diagnose` refines it into cannot name two different things. An empty
`Diagnosis` is NOT that value and is the reason the screen is there: a caller
reads two empty lists as "no constraint problem found", the one direction a
poisoned dependency analysis must never report. `Conflicting` rather than
`Redundant` because "removing one changes nothing" is itself a claim about
geometry nothing here can support, while `Conflicting` says only that no
constraint has been proven consistent. All of these are deliberate design
choices, not oversights: `Sketch.Verify` is the call that reports the condition
itself
(`VerificationReport.NonFinitePoints`/`NonFiniteEntities`/`NonFiniteDimensions`/`NonFiniteConstraints`);
these bare reads only guarantee they never answer in the BLESSING direction.

### The two per-handle reads

**The two PER-HANDLE reads — `Point.IsFullyConstrained` and
`Sketch.EntityIsFullyConstrained` — take the same stance and report `false` on
non-finite geometry**, which is the answer that agrees with the aggregate reads
rather than contradicting them: both otherwise answer from the null-space
support the poisoned Jacobian produces, so on the very fixture where
`FreePoints` names every point and `DOF` reports the total variable count, the
per-handle pair certified "nothing here can move" for geometry nothing analysed.
`false` is already each one's documented refusal for a foreign, removed or nil
handle, so the two conditions share one answer. The screen applies uniformly,
`Sketch.Origin()` and origin-drawn geometry included — `FreePoints` excludes the
origin only because it is not in `s.points`, which is a statement about which
slice is walked and not an exemption.
`TestNonFinitePerHandleReadsAreMaximumIgnorance` and its finite control
`TestFinitePerHandleReadsAreUnchanged` (`nurbs_non_finite_test.go`) pin both
halves over the all-grounded and the constrained fixture.

### `EntityIsFullyConstrained` screens its handle first

**`EntityIsFullyConstrained` SCREENS its handle through `foreignInput` first**,
the same predicate the grounding API and the modification tools use, so this
read cannot diverge from what `Verify` reports. A variable index means something
only in the sketch that allocated it, and this method answers by looking the
handle's indices up in THIS sketch's null-space support — so unscreened, a
foreign entity is judged by unrelated local variables (a genuinely 3-DOF foreign
circle read *fully constrained* through a DOF-0 sketch, whose support is empty),
a removed one by retired variables, and a nil or TYPED-nil one panicked in
`entityPoints` (reachable in one line: `Sketch.EntityByName` returns an untyped
nil on a miss). **Every one of those errs toward BLESSING** a handle the sketch
never examined, the direction an oracle must never fail in. The refusal is
`false` — the only answer that does not certify "nothing here can move", and the
same answer the screened `EntityFixed` already gives for those inputs, so the
two bare-bool entity reads agree.

### `movableVars`/`conflictAnalysis` carry the screen

**`Sketch.movableVars` and
`Sketch.conflictAnalysis` are two of the THREE primitives that CARRY the
non-finite screen in a final return** (see the `verify.go` row), so every
free-point read — `FreePoints`, both per-handle bools, and the DOF colouring in
`annotate.go` — and every dependency read — `Diagnose`, `RedundantConstraints`,
`Verify`'s `Redundant`/`Conflicts` — is screened by the one call it already
makes rather than by a separate `hasNonFiniteVars` beside it. `conflictAnalysis`
screens ABOVE its own zero-row shortcut, so the branch that builds no Jacobian
is covered by the same return and no caller keeps a direct check.

### `pointMovable` — the one null-space-support definition

**`pointMovable` is the ONE definition of "is this point in the null-space
support"**, the point-level twin of `entityMovable`, read by all three, so a
point cannot read free through one and constrained through another.
**`entityMovable` and `pointMovable` stay deliberately UNSCREENED**: every
caller has already screened the handle and the geometry through `movableVars`'s
own second return. `entity_constrained_ownership_test.go` pins the refusal per
input shape (foreign at both index regimes, removed, nil, typed nil, rewired
foreign point), the agreement with `EntityFixed`, and — the load-bearing half —
the owned answers unchanged, origin-drawn geometry included, since `owns`
carries the origin exception.

### `Point.IsFullyConstrained` carries the same guard

**`Point.IsFullyConstrained` carries the same
guard**, `if p == nil \|\| p.s == nil \|\| !p.s.owns(p) { return false }`: a nil
receiver and the externally-constructible zero value `&Point{}` (every field of
`Point` is unexported, but a caller can still write the literal) both panic on
`p.s.movableVars()` without it, and a removed point's
retired-but-never-reclaimed variables would otherwise read *fully constrained*
while its former sketch still has free DOF — the same blessing direction
`EntityIsFullyConstrained` was corrected for. The `p.s == nil` clause is
required specifically for the zero value, since `owns` dereferences `s.origin`
and a nil-receiver call would trade one panic for another. Unlike the entity
twin there is **no foreign-sketch hole**: the method reads through the point's
own sketch (`p.s.movableVars()`), so a point of another sketch is answered
correctly by its own owner at any index — `owns` here only catches
nil/zero-value/dead handles. `point_constrained_ownership_test.go` pins the
refusals (nil, zero value, `PointByName` miss, removed), agreement with
`EntityIsFullyConstrained` on nil and removed inputs, and the owned answers
unchanged (free, pinned, origin, reference point, and a point of another
sketch).

## `verify.go` — the headless-oracle report

### Overview

`Sketch.Verify(ctx context.Context, ...VerifyOption) *VerificationReport`: the
headless-oracle aggregation layer — one non-mutating call gathering solvability,
DOF, `Status`, redundant constraints, conflict sets, free points, profiles +
their validity (`ProfilesValid`/`InvalidProfiles` — self-intersecting/degenerate
regions gate `Trustworthy()`), stale/broken/foreign reference signals, parameter
unit-kind validity (`ParametersValid`), the **advisory** `RankMargin` (how far
the STRUCTURAL rank/DOF decision sits from the rank-zero cutoff — a fragility
hint; now scale-invariant, computed on the nondimensional Jacobian, but still
does NOT gate `Trustworthy()` — it measures a coarser, different question than
conditioning), the **scale-invariant** `Conditioning` (`conditioning.go`: the
reciprocal condition number of the nondimensionalized Jacobian — this one DOES
gate `Trustworthy()`, below a tolerance-derived `max(1e-6, 4·√tol)` threshold),
`Trustworthy()`, and (opt-in via `WithProbe`) discrete ambiguity. A pure
consumer of the diagnostic building blocks. `WithoutProfiles` skips only the
profile and chain arrangement. `ProfilesAnalysed` reports whether those fields
were measured. When core analysis runs, `Check` reports `ErrProfilesUnmeasured`;
an earlier stop reports `ErrVerificationIncomplete` instead.

### `Chains`/`InvalidChains` are reported, never asserted

The report carries the arrangement's OPEN publication beside its regions
(`Chains`/`InvalidChains`, from the same `buildProfiles` call, so a consumer
wanting both does not arrange twice). Neither gates `Trustworthy()`, and that
omission is deliberate: an open run is as often incidental drafting leftovers as
it is geometry anyone means to sweep, so failing a whole sketch on one would
report an obstacle where there is no plan to build. Nothing is lost by it — a
degenerate arrangement already fails the verdict through `ProfilesValid`, and a
self-touching walk is a property of the one chain a consumer is about to sweep,
which it reads off `Chain.Valid` at that point. So `Check` gains no sentinel
here, and the general rule above ("a new condition goes in `Check`") is not being
bent: this is not a condition.

### `Verify` builds its Jacobian once

**A single `Verify` call builds the committed
nondimensional Jacobian exactly once and shares it among its own analyses**,
instead of the rank/DOF, conditioning, conflict/redundancy and free-point
passes each rebuilding it. `conditioning.go`'s `committedJacobian` holds the
free-variable list, the residual row count and kinds, and the matrix itself;
`Sketch.buildCommittedJacobian` builds one, screened by the same non-finite
guard `committedRankAnalysis`, `conflictAnalysis` and `movableVars` each carry
when called on their own. `Sketch.verifyCore` builds it once, right after
establishing `Solvable`/`Residual`, uses it for `rankAnalysisOn` and
`conflictAnalysisOn`, and returns it to `Verify` for `conditioningOn` and
`movableVarsOn` — the `…On` counterparts of
`committedRankAnalysis`/`conflictAnalysis`/`movableVars` that read a prebuilt
matrix instead of building their own; `conditioningOn` has no such standalone
counterpart, since the `Conditioning` report field is computed only inside
`Verify`, straight from this same shared matrix. The two consumers that
mutate their matrix in place during elimination (`rankAnalysisOfMatrix`,
`movableVarsOn`) clone it first
(`cloneMatrix`), since the same `committedJacobian.A` is still read by the
other consumers in the same call; the two that only read rows
(`conflictAnalysisOn`, `singularValueExtremes`) need no clone.

This sharing is sound only WITHIN one `Verify`/`badgeVerify` call, and only because nothing
between building the Jacobian and its last consumer moves the sketch: the sole
code that touches `s.vars` in that span is `scaledJacobian` itself, which
perturbs one variable at a time and restores its exact original bit pattern
before returning, and every consumer only reads. It is never cached across
calls: there is no `committedJacobian` field on `Sketch`, nothing is keyed by
`Sketch.Revision`, and no `committedJacobian` value is passed to anything
reachable from another public method. The public `Sketch.DOF`, `Sketch.Diagnose`,
`Sketch.FreePoints` and `Sketch.RedundantConstraints` keep building their own
matrix on every call — only the `verifyCore` path's internal use is shared, and
only for the duration of that one call.


### `Verify` skips two O(n³) passes when it can

**`Verify` runs the Gram–Schmidt dependency pass only when the rank analysis
found a dependent row**: `conflictAnalysisOn(cj, fullRowRank)` returns no
flagged constraint when `rank == cj.m`, because independent rows cannot be
dependent. `CheckConstraint`/`conflictAnalysis` pass `false` and always run the
pass. **`WithoutConditioning` skips the singular-value pass** that fills
`Conditioning`; the report then holds NaN there, sets `conditioningSkipped`, and
`Check` reports `ErrConditioningUnmeasured` instead of reading the NaN as a
near-singular system. Status, DOF, redundancy and conflicts are unchanged.

### `singularValueExtremes` takes a banded path on narrow sparse matrices

**`singularValueExtremes` tries `bandedSingularValueExtremes`
(`conditioning_banded.go`) first and falls back to the dense Householder
kernel when it declines.** The banded path reorders columns by reverse
Cuthill–McKee, Givens-triangularizes into a banded R, bulge-chases to bidiagonal
form, then ends in the same `bidiagonalExtremes` bisection. Cost is
O(m·β² + n²·β) for bandwidth β instead of O(m·n²), which is what lets a
ring-shaped sketch (thousands of variables) verify in seconds.

- It declines → dense kernel answers: n < `bandedMinCols`, m < n, a non-finite
  entry, a row over `bandedMaxRowNNZ` nonzeros, fewer nonzero rows than columns,
  or (β+1)·`bandedWidthDiv` > n. NEVER make it answer those cases → small
  sketches keep dense results bit for bit, and the NaN path stays in one place.
- Results agree with the dense kernel to the orthogonal-transform rounding level,
  not bit for bit. `conditioning_banded_internal_test.go` pins the agreement.
- Determinism holds: ordering ties break by index, rows sort stably, no maps in
  the numeric path.
- The rank elimination (`rankAnalysisOfMatrix`) and `movableVarsOn` are still
  dense; they cost seconds, not minutes, at ~1800 points.

### The trust verdict has one definition and two shapes

**The trust verdict has ONE
definition and two shapes**: `Check() Reasons` returns one wrapped sentinel per
failed condition, in emission order (`ErrBrokenReference`, `ErrForeignHandle`,
`ErrNonFiniteGeometry`, `ErrVerificationIncomplete`, `ErrUnsolvable`,
`ErrNotFullyConstrained`, `ErrConflicting`, `ErrRedundant`, `ErrStaleReference`,
`ErrInvalidProfile`, `ErrInvalidParameter`, `ErrNearSingular`,
`ErrProbeIncomplete`, `ErrAmbiguous`), and `Trustworthy()` **is** `Check() ==
nil` rather than a second copy of the condition list — so a condition added to
one is added to both and they cannot drift. `Reasons` is `error` + `Unwrap()
[]error`, so `errors.Is` matches through it AND a caller can waive ONE condition
per reason (the reported case: a sketch built from unsigned constraints is
ambiguous by design, and its consumer must still enforce everything else).

### A new condition goes in `Check`, never in `Trustworthy`

**A
new condition goes in `Check`, never in `Trustworthy`**, and it is fatal by
default for every waiving caller, since it is not in their waiver list — which
is the whole reason a caller must not hand-copy the verdict (a copy silently
stops checking what is added next, and cannot reproduce the conditioning gate at
all: `condGate` is unexported).

### Every reason wraps its sentinel

**Every reason WRAPS its sentinel** —
`fmt.Errorf("%w: …", sentinel)` carrying that condition's own specifics (the
residual, the counts, the probe's error) — never the bare sentinel value, which
answers `errors.Is` by identity while `errors.Unwrap` returns nil, breaking the
`Reasons.Unwrap` contract.

### `Check` asserts only conditions `Verify` evaluated

**`Check` asserts only conditions `Verify` actually
evaluated**: a nil, corrupt or foreign handle stops `Verify` at the
reference-integrity scan (it would panic the residual/profile passes),
non-finite geometry stops it the same way, right beside that scan, and staleness
reports on the skipped path per the `scanReferenceStaleness` note below, which
owns that ordering and its one exception. In every case the fields the skipped
passes never wrote hold zero values that are NOT verdicts, and reporting them
would block a caller waiving `ErrForeignHandle` on failures nobody tested. The
verdict still fails on that path in every case, including the one where a nil
constraint operand is the only finding, since `ErrVerificationIncomplete` is
itself a failed condition. `Check` returns a **literal nil** on the clean path —
never a nil `*reasons` inside a non-nil interface, which would make `err != nil`
true for a sound sketch (`verify_check_test.go` pins it).

`WithoutProfiles` skips only the arrangement pass. `Analysed` stays true for the
solvability, constraint, conditioning and parameter passes, while
`ProfilesAnalysed` is false. When those passes run, `Check` reports
`ErrProfilesUnmeasured` instead of asserting `ErrInvalidProfile`. If verification
stops earlier, `Check` reports `ErrVerificationIncomplete`. Neither report can
pass `Trustworthy` without a profile validity result.

### Non-finite geometry is screened on the geometry

**Non-finite geometry
(`non_finite.go`) is screened on the GEOMETRY, never on a Jacobian built from
it** — a Jacobian-level guard cannot catch the sharpest case, a DOF-0 candidate
whose every point is fixed, which builds a perfectly finite zero-column matrix
and hits `conditioning`'s own `len(free)==0` shortcut (+Inf, maximal trust)
without ever looking at a value. `Sketch.nonFiniteVars` scans `s.vars` directly
for a NaN or infinite point coordinate, entity shape variable, dimension target,
or constraint-owned auxiliary variable (a spline foot parameter, a tangency
slack, a conic-tangency contact witness — enumerated per constraint type by
`auxVars`, `non_finite.go`, mirroring `entityShapeVars`), regardless of
`s.fixed`: a FIXED poisoned point still poisons the finite-difference centroid
every rank/DOF/conditioning pass subtracts (`positionShift`'s centroid is taken
over ALL points), so it still corrupts the analysis of every OTHER point's
constraints, and the partial-pivot elimination that decides rank
(`rankAnalysisOfMatrix`, `movableVars`) reads a non-finite pivot two different
ways depending on where it lands — never selected (an undercount) or, once
selected, never rejected either (an overcount) — so no rank computed from a
poisoned matrix is trustworthy in either direction. An aux variable is seeded
FINITE at allocation time but is then a free unknown the solver moves like any
other, so it can go non-finite (e.g. an extreme-but-finite `ArcLength` target
driving its unwrapped-sweep `theta` to NaN) with every authored point, entity
and dimension target still finite — a gap the three-source scan alone could not
see. `Verify` runs the scan beside `scanReferenceIntegrity` and takes the SAME
early-out a foreign handle already does: the finding is recorded on
`NonFinitePoints`/`NonFiniteEntities`/`NonFiniteDimensions`/`NonFiniteConstraints`,
`Check` reports it as `ErrNonFiniteGeometry` — the same sentinel the exporters
already return for the analogous defect in their own output (see the
`svg.go`/`png.go`/`dxf.go` row) — ahead of `ErrVerificationIncomplete`, and the
skipped analysis leaves `DOF`/`FreePoints`/`Profiles`/`Conditioning` at their
unevaluated zero values exactly as a foreign handle does.

### `Conditioning` is initialized below the early-out

**`Conditioning` is
initialized BELOW the early-out, never on the report literal, and that placement
is load-bearing on BOTH causes**: `+Inf` is this field's "not applicable" value
and therefore its BEST possible reading, so set on the literal it survives the
skip and has a report that evaluated nothing carry maximal trust in the one
field the gate reads — the blessing direction, and a contradiction of the report
doc's own promise that every unevaluated field holds its zero value.

### `Status` stays at its zero value on the skipped path

**`Status`
leaves at its zero value on the skipped path too, exactly like every other
unevaluated field, on BOTH early-out causes** — a foreign handle and non-finite
geometry alike. `Overconstrained` is not that value: its own doc comment says
redundant or conflicting constraints are present, and `Conflicts`/`Redundant`
both read empty on the same report.
`TestCheckSkippedAnalysisReportsOnlyWhatRan`'s foreign-handle subtest and
`TestAllFixedNaNPointIsNoLongerFalselyBlessed`'s non-finite fixture
(`nurbs_non_finite_test.go`) both pin `Status` at the zero value,
`Underconstrained`, on the skipped path. `Sketch.CheckConstraint`
(`diagnose.go`) refuses the same candidate-independent way, before ever probing
the candidate, since its rank probe is exactly as vulnerable to a non-finite
pivot; `DOF`, `FreePoints` and `Diagnose` have no error return and so cannot
refuse, and instead answer with a documented MAXIMUM-IGNORANCE value (see the
`solver.go`/`diagnose.go` rows) rather than a number computed from a poisoned
matrix.

### The three primitives that carry the non-finite screen

**THE SCREEN IS CARRIED BY THE THREE PRIMITIVES EVERY VERDICT IN THIS
FAMILY DERIVES FROM, never by each reader calling it**: `Sketch.movableVars`
(`diagnose.go`), `Sketch.rank`/`committedRankAnalysis` (`solver_rank.go`) and
`Sketch.conflictAnalysis` (`diagnose.go`, the dependency pass behind
`Diagnose`/`RedundantConstraints`/`Verify`'s `Redundant`/`Conflicts`) each
return a final `ok`, false exactly when `hasNonFiniteVars` holds, so **a new
reader must ACCOUNT for the screen at the call site** instead of never meeting
it — the same enforcement shape the sealed `Entity.isNil` uses at the
`addEntity` funnel, and the only one Go offers, since it can require a second
return be handled but not that a method be called. Its enforcement stops there:
a reader may still discard the screen with the blank identifier, so this is a
chokepoint that makes the screen unmissable, NOT a proof that no reader can
ignore it. Each caller then translates `ok=false` into ITS OWN non-blessing
answer — a refusal where there is an error return (`CheckConstraint`,
`ProbeConfigurations`), the documented not-computed sentinel where there is one
(`Result.DOF`), the maximum-ignorance value where there is neither (`DOF`,
`FreePoints`), `false` for the per-handle bools, everything drawn free for the
DOF colouring — and those answers are legitimately different and deliberately
NOT unified; what is unified is the fact behind them. The ONE branch that must
ask the screen directly is a caller whose rank pass does not run at all (no
residual rows: `DOF`, `Solve`, `ProbeConfigurations`), since there is no second
return to carry it there; `conflictAnalysis` has that branch INSIDE itself and
screens above it, so its callers need no direct check.

### The scan covers every dimension target, driven ones included

**The scan covers
EVERY dimension target, DRIVEN ONES INCLUDED**, which the poisoned-analysis
argument does not imply: `residuals()` skips a driven dimension, so its target
never reaches a Jacobian, but it is still a value no writer can write —
`MarshalJSON` fails on it and the exporters refuse it — and with driven targets
excluded `Verify` reported such a sketch fully constrained and TRUSTWORTHY,
breaking the serialization row's stated invariant that a sketch its report
blesses always marshals. It is also permanent: `refreshDriven` recomputes
`d.base()+r[0]`, both non-finite. The accepted cost is that the bare reads
answer with maximum ignorance, and `Verify` skips its analysis, for a sketch
whose rank pass would in fact have been sound — the conservative direction, and
the alternative (a second, narrower notion of "non-finite") gives one fact two
answers. `CheckConstraint` keeps its driven-CANDIDATE exemption, a DIFFERENT
question: an uncommitted driven candidate is never ranked, so no verdict about
IT is computed.

### `scanReferenceStaleness` runs before the early-out

**`scanReferenceStaleness` runs BEFORE the early-out, on both
non-nil-corrupt skip causes**, since it reads snapshot provenance flags neither
a foreign handle nor a non-finite value can corrupt — and its zero value is the
BLESSING one (`Stale=false` reads "verified against a current 3D snapshot"), so
skipping it turned a genuinely stale reference into a clean one with nothing
left to say otherwise. It still sits behind the NIL-corrupt cause, the one thing
that can panic it (an entity's staleness derives from its defining points), so
on that cause alone the staleness trio is left at its zero value and `Check`
reports no `ErrStaleReference` even against a genuinely stale reference.
`ErrStaleReference` is accordingly in `Check`'s pre-analysis reason group.

### `VerificationReport.Analysed()` — the exported form of the skip

**`VerificationReport.Analysed()` is the exported form of the skip**, since a
report is not self-describing: every field the skipped passes never wrote holds
a zero value that is ALSO a legitimate analysed reading (`DOF` 0 is fully
constrained, `Status` is `Underconstrained`, `Conditioning` 0 is singular), so
an external consumer that renders or gates on any of them has no other way to
know. It is exactly "no `ErrVerificationIncomplete` among the reasons";
`writeStatusBadge` reads it.

## `probe.go` — the ambiguity probe

### Overview

`Sketch.ProbeConfigurations`: multi-solution ambiguity probe — deterministic
multi-start search (structured mirrors + splitmix64 restarts) for the discrete
configurations a DOF-0 sketch admits. A falsifier: ≥2 found proves ambiguity, 1
never proves uniqueness. Design in `docs/ambiguity-probe-design.md`.

### The probe refuses on non-finite geometry

**It
REFUSES with `ErrNonFiniteGeometry` on non-finite geometry**, taking its DOF-0
precondition from `rank`'s screened second return (and asking the screen
directly on the zero-row branch, which never reaches that pass): the
precondition and every configuration the search then accepts are re-solves of
the same poisoned geometry. It HAS an error return, so it refuses the way
`CheckConstraint` does rather than fabricate a verdict — which is also what
makes the direct call agree with `Verify(WithProbe)`, which already never
reaches it on this state.

### `Configuration.PointXY` screens its point

**`Configuration.PointXY` SCREENS its point through
`owns` before indexing the configuration's captured variable vector by its
`xi`/`yi`** — the same predicate the grounding API, `scanReferenceIntegrity` and
`foreignInput` use, so this read cannot diverge from what `Verify` reports, and
it carries the origin exception so `Sketch.Origin()` still reads correctly.
Those indices only mean anything in the sketch the configuration came from:
unscreened, a foreign point can alias one of this sketch's variables at a small
index (silently reading the wrong coordinates — the sharpest case, a foreign
point aliasing a GROUNDED local variable, reads identical across every
configuration, so a consumer diffing two configurations for ambiguity reads a
false "no difference"), run off the captured vector at a large index (a panic in
a documented non-panicking call), or be a point this sketch has since removed
(answering from a retired slot, or from whatever point now occupies its old id —
`owns` catches this by identity, not by index range). The refusal is `(NaN,
NaN)`, the float analog of the bare-bool refusals elsewhere (`EntityFixed`,
`EntityIsFullyConstrained`): every comparison against NaN is false, so a
consumer diffing configurations reads "different", the safe direction, never a
false "identical". `probe_ownership_test.go` pins the refusal at both index
regimes and against a removed point, and — the load-bearing half — an owned
point, `s.Origin()`, and every point of the sketch reading unchanged across
every configuration the probe returns.

## `enclose.go` — the certified enclosure

### Overview

`Sketch.Enclose(ctx, driver, lo, hi, ...EncloseOption) (*Enclosure, error)`:
interval Krawczyk certificate of the EXACT solution over a range of one driving
dimension's value. Design + claims in `docs/certified-enclosure-design.md` (the
authority). Files: `enclose.go` (API, piece loop, ties, tightness, fingerprint),
`enclose_system.go` (certified equations, interval Jacobian, `krawczykBoxes`),
`enclose_fold.go` (`FoldError`, swapped-parameter curve, `foldKrawczyk`),
`interval.go` (outward-rounded arithmetic), `interval_trig.go` (proven
sin/cos/atan2 bounds).

### Rules

- NEVER feed the certified path from `residual()` or the central-difference
  Jacobian. Each supported kind has a restated equation with the SAME zero set
  inside the box + closed-form partials in `certEquationsOf`. Adding a kind →
  add its equation, its partials, and any side condition that makes the zero
  sets agree (the angle's `cross·sin θ + dot·cos θ > 0`).
- Unsupported kind anywhere (driving OR driven, internal ones included) →
  `ErrUncertifiedConstraint` for the whole sketch. NEVER skip a constraint the
  certified system cannot read; the claim is about every equation.
- NEVER trust `math.Sin`/`Cos`/`Atan2` for a bound. Use `sinCosPoint`
  (fixed-point Taylor + tracked error), `sinCosRange`, `atan2Point`
  (bracket-and-verify), `atan2Box`.
- Every interval op rounds outward via `down`/`up`. Write products as
  `float64(a*b)` → forbids FMA fusion per the Go spec.
- Exception: `krawczykBoxes` forms its sums of products (`c`, the cells of
  `I − Y·F_x`, the rows of `K`) in plain float arithmetic and widens each sum
  once by the A160 bound (`sumGain`, `.claude/docs/proofs.md`). Changing a sum's
  term count or order → recheck that `sumGain`'s argument and the `2^-1074`
  multiple still cover it.
- A refusal returns a NIL enclosure. NEVER return a partial enclosure with an
  error.
- `Enclose` restores `s.vars`, the driver's `dimBase` and every
  `WithTargetRange` target's `dimBase` in a `defer`, on success and refusal →
  `Revision` unchanged. NEVER call `Solve` or
  `refreshDriven` from the certified path; it runs `lm` directly.
- Determinism (bit-identical on the same state) is part of the contract. NEVER
  add map iteration, randomness, or goroutines to the run.
- Uniqueness is per piece box, never per hull. NEVER document the hull as a
  uniqueness box.
- Piece ties: accept a piece only when the certified point boxes at BOTH ends
  lie in its uniqueness box `X`. `WithContinuation` reuses the same check
  against the previous enclosure's end box. Removing a tie breaks the
  one-branch claim.
- `WithTargetRange`/`WithFixedBox` are interval PARAMETERS, never split into
  pieces. A ranged target lives in its equation as an `Interval`
  (`certDistance.d`, `certAffine.k`, `certAngle.sin`/`cos` via `sinCosRange`);
  a boxed fixed var lives in `certSystem.params` and reads its interval in
  `krawczykBoxes`'s `base` (residual, `X`, published `K`). `Y` stays built at the
  float point. NEVER give a param var a Jacobian column.
- Piece-centre solve (`tryPiece`) stops at `encloseCentreTol` (1e-6); every
  other solve (start at `lo`, each piece end → point box, next seed,
  `endVars`) MUST reach `encloseSolveTol` (1e-10). On a failed attempt,
  polish the centre to `encloseSolveTol` and retry once. Soundness needs only
  x̃ ∈ X (A14); the tightness rule (`pieceSlackAbs`) is what needs accuracy →
  a looser centre (1e-5 and up) changes piece counts and Krawczyk passes.
- Float solves read each range's midpoint + each box's center, written ONLY
  when it differs from the current value → a zero-width range on a dimension's
  own target is bit-identical to no option (T7 in `enclose_test.go` pins it).
- `WithContinuation` MUST refuse unless the continued enclosure's ranges and
  boxes equal this call's (`Enclosure.targets`/`boxes`, sorted by constraint
  index / point var). Its end box covers only its own parameters.
- `IsStale` uses `encloseFingerprint` (Revision + fixed flags + per-constraint
  kind/operand vars/target/driven). A new input the certified equations read →
  hash it there.
- Angles: `sinCosPoint` sums Taylor directly for `|x| ≤ maxTaylorArg` (64) and
  reduces by whole turns (`reduceTurns`, exact rationals over `piLo`/`piHi`)
  up to `maxTrigArg` (2^40).
- Changing the direct path's precision (`seriesFracBits`), stop thresholds or
  term step → count float64 ends that move vs `main` + run decad's tests via a
  scratch `go.work` before merge. decad pins results under 64 rad; soundness
  holds for any precision, bit-identity does not.
- The direct path sums at the precision `seriesFracBits` picks: two words
  (`sinCosSeriesPair`) at `pairFracBits`, fixed-width words
  (`sinCosSeriesWords`) at `trigFracBits`, `sinCosSeriesBig` at the same
  precision on a product overflow. All three MUST form the same integers at a
  given precision; `TestSinCosSeriesWordsMatchesBig` pins it → change them
  together.
- `sinCosRange` decides whether a multiple of π/2 may lie in q from
  `halfPiTable`'s outward float bounds for `|k| ≤ halfPiTableK`;
  `TestHalfPiMayLieInMatchesRats` pins it against the exact rational test.

### Fold certificate rules

- `certifyFold` runs ONLY where `run`'s halving loop gives up mid-range. Any
  failure inside it → return the original `ErrNotCertified` error, never a
  weaker claim.
- Every new `certEquation` MUST implement `dq` (∂/∂q of its rows, zero when
  the driver does not enter). `foldKrawczyk` puts `dq` in column `ck`.
- `foldKrawczyk` uses the mean-value split for the parameter `s`. NEVER switch
  it to `krawczykBoxes`'s unsplit `F(x̃, Q)` form → `q`'s box widens to first order
  and `Fold` can no longer reach 1e-9.
- Claimed bounds come ONLY from tied pieces: `fHi` = max piece `K` q upper end,
  `fLo` = max tied endpoint-box q lower end. `foldCert.ref` (the untied box at
  the float turning point) steers the split only. NEVER fold it into `fLo`.
- Required before returning `*FoldError`: both end boxes `q.Hi < qc`;
  `holds` (the branch's box at `qc` inside every overlapping piece's `X`);
  `fHi < hi`. Dropping any one breaks the exit argument in `enclose_fold.go`'s
  header comment.
- A `Distance` driver needs `Xq.Lo > 0` in every `foldKrawczyk` box
  (`certSystem.driverDistance`).
