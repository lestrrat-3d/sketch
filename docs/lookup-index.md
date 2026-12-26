# Source lookup index

From the repository root, generate with `go run ./_lookup` and check with `go run ./_lookup -check`.

This index covers the root, geom, param and sketchtest packages.
It omits tests, examples, internal commands and tooling.

| File | Exported declarations |
|---|---|
| `annotate.go` | WithDimensions, WithConstraints, WithDOFColoring, WithConflicts, WithStatusBadge, WithProfileFill, WithAnnotationColor, WithAnnotationScale, WithPixelWidth |
| `attachment.go` | AttachmentKey, NewAttachmentKey, AttachmentKey.Attach, AttachmentKey.Load, AttachmentKey.Present |
| `chains.go` | Chain, Chain.Sketch, Chain.Revision, Chain.IsStale, Sketch.Chains |
| `compound.go` | ErrInvalidShape, Rectangle, Sketch.CreateRectangle, Polygon, Sketch.CreatePolygon, Slot, Sketch.CreateSlot, Sketch.CreateArcThreePoints, Sketch.CreateArcTangent, Sketch.CreateCircleThreeTangents |
| `compound.go` | ArcSlot, Sketch.CreateArcSlot |
| `cone_fit_crossing.go` | ErrConeFitCrossing, ConeFitCrossing, ConeFitCrossing.Spline, ConeFitCrossing.Cone, ConeFitCrossing.SketchRevision, ConeFitCrossing.T, ConeFitCrossing.TBounds, ConeFitCrossing.BeforeSide |
| `cone_fit_crossing.go` | ConeFitCrossing.AfterSide, ConeFitCrossing.IsStale, Sketch.CertifyConeFitCrossing, ConeFitCrossing.PointBounds, ConeFitCrossing.TangentBounds, ConeFitCrossing.DerivativeBound |
| `cone_fit_crossing.go` | ConeFitCrossing.MarginBefore, ConeFitCrossing.MarginAfter |
| `cone_line.go` | ConeSection, ConeLineCrossing, ConeLineCrossing.Line, ConeLineCrossing.Cone, ConeLineCrossing.SketchRevision, ConeLineCrossing.T, ConeLineCrossing.TBounds, ConeLineCrossing.Point |
| `cone_line.go` | ConeLineCrossing.TExact, ConeLineCrossing.IsStale, ErrConeLineCrossing, Sketch.CertifyConeLineCrossing |
| `cone_side.go` | ConeSide, ConeOutside, ConeInside, ErrConeCurveSide, ConeCurveSide, ConeCurveSide.Entity, ConeCurveSide.Cone, ConeCurveSide.ImplicitMargin, ConeCurveSide.Side, ConeCurveSide.IsStale |
| `cone_side.go` | Sketch.CertifyConeCurveSide |
| `constraint.go` | Constraint, NewCoincident, NewHorizontal, NewVertical, NewHorizontalPoints, NewVerticalPoints, NewParallel, NewPerpendicular, NewPointOnLine, NewPointOnNormal, NewCollinear, NewPointOnCircle |
| `constraint.go` | NewPointOnArc, NewMidpoint, NewMidpointOf, NewSymmetric, NewSymmetricLines, NewSymmetricCircles, NewSymmetricArcs, NewConcentric, NewEqual, NewEqualRadius |
| `constraint_conic.go` | NewPointOnEllipticalArc, NewPointOnConic, NewTangentToConic, NewTangentEllipseCircular, NewTangentEllipses, NewPointOnEllipse, NewTangentEllipse |
| `constraint_dimension.go` | Distance, NewDistance, HorizontalDistance, NewHorizontalDistance, VerticalDistance, NewVerticalDistance, DistancePointLine, NewDistancePointLine, DistancePointCircle |
| `constraint_dimension.go` | NewDistancePointCircle, DistanceLineCircle, NewDistanceLineCircle, DistancePointArc, NewDistancePointArc, DistancePointArc.SetDriven, DistanceLineArc, NewDistanceLineArc |
| `constraint_dimension.go` | DistanceLineArc.SetDriven, DistanceLines, NewDistanceLines, Offset, NewOffset, RadialOffset, NewRadialOffset, Radius, NewRadius, Diameter, NewDiameter, ArcLength, NewArcLength |
| `constraint_dimension.go` | ArcLength.SetDriven, NewEqualLineArc, Angle, NewAngle, SemiMajor, NewSemiMajor, SemiMinor, NewSemiMinor, EllipseRotation, NewEllipseRotation |
| `constraint_spline.go` | NewPointOnSpline, NewTangentToSpline, NewPointOnClosedSpline, NewPointOnFitSpline, NewTangentToClosedSpline, NewTangentToFitSpline, NewPointOnNURBS, NewTangentToNURBS |
| `constraint_tangent.go` | NewTangent, NewTangentCircles |
| `diagnose.go` | ErrOverconstrained, ErrCorruptHandle, Diagnosis, Sketch.Diagnose, ConflictSet, Sketch.CheckConstraint, Sketch.FreePoints, Point.IsFullyConstrained, Sketch.EntityIsFullyConstrained |
| `doc.go` | Package sketch is a standalone, fully programmable parametric 2D sketch engine in the spirit of the sketch environment in Autodesk Fusion. |
| `dxf.go` | DXFOption, WithWorldSpace, Sketch.DXF |
| `enclose.go` | ErrUncertifiedConstraint, ErrNotCertified, EncloseOption, WithContinuation, WithMaxPieces, WithTargetRange, WithFixedBox, Enclosure, EnclosurePiece, EnclosurePiece.Range, EnclosurePiece.PointBox |
| `enclose.go` | EnclosurePiece.Driven, Enclosure.Range, Enclosure.Pieces, Enclosure.PointBox, Enclosure.Driven, Enclosure.IsStale, Sketch.Enclose |
| `enclose_fold.go` | FoldError, FoldError.Error, FoldError.Unwrap |
| `frame.go` | WithFrame, WithGrid, WithGridSpacing, WithFramePadding, WatermarkText |
| `interval.go` | Interval, Interval.Contains |
| `introspect.go` | ConstraintKind, ConstraintRefs, ConstraintResiduals, IsInternal |
| `json.go` | Sketch.MarshalJSON |
| `json_decode.go` | Sketch.UnmarshalJSON |
| `json_world.go` | ErrWrongDocumentKind, ErrMissingPlane, World.MarshalJSON, World.UnmarshalJSON |
| `labels.go` | WithLabels |
| `loops.go` | ErrInvalidLoop, ErrLoopEmpty, ErrLoopNilEntity, ErrLoopForeignEntity, ErrLoopDuplicateEntity, ErrLoopSpanRange, Loop, LoopSpan, Loop.Spans, Loop.Entities, Loop.Removed, ContainmentState |
| `loops.go` | ContainmentUndeclared, ContainmentInside, ContainmentOutside, ContainmentUnproven, ContainmentReason, ReasonNone, ReasonGap, ReasonSelfCrossing, ReasonKind, ReasonComponent, ReasonCoincident |
| `loops.go` | ReasonInconsistent, ReasonInvalid, ReasonStale, ReasonSpanBound, Containment, Sketch.DeclareLoop, Sketch.DeclareLoopSpans, Sketch.Loops, Sketch.RemoveLoop, Profile.Containment, Profile.Containments |
| `names.go` | Sketch.SetConstraintName, Sketch.ConstraintName, Sketch.PointByName, Sketch.EntityByName, Sketch.ConstraintByName |
| `nurbs.go` | NURBS, NURBS.IsConstruction, NURBS.SetConstruction, NURBS.IsStale, NURBS.Degree, NURBS.Knots, NURBS.Weights, NURBS.Rational, NURBS.Geometry, NURBS.Eval, NURBS.Polyline, ClampedUniformKnots |
| `nurbs.go` | Sketch.CreateNURBS |
| `parameters.go` | Dimension, DriverExpr, ErrTableMismatch, Sketch.Units, Sketch.SetUnits, Sketch.AddConstraint, Sketch.Params, Sketch.Bind, Sketch.Unbind, Sketch.ApplyParameters |
| `plane.go` | ErrForeignPlane, ErrPlaneInUse, ErrStandardDatum, ErrPlaneRemoved, ErrNotOffsetPlane, Plane, Plane.Name, Plane.SetName, Plane.ID, Plane.Frame |
| `png.go` | PNGOption, WithScale, Sketch.PNG |
| `probe.go` | ErrUnderconstrained, ProbeOption, WithRestarts, WithSeed, Configuration, Configuration.PointXY, Configuration.Apply, ProbeResult, ProbeResult.Ambiguous, Sketch.ProbeConfigurations |
| `profile_built.go` | Profile.AsBuilt |
| `profile_junction_line_arc_quarter.go` | JunctionCharge, JunctionRawVisit, JunctionRootProof, JunctionWork, JunctionDecline, JunctionDeclineSink, JunctionOccurrence, QuarterArcJunction, QuarterArcJunction.Sources |
| `profile_junction_line_arc_quarter.go` | QuarterArcJunction.Point, QuarterArcJunction.Parameters, QuarterArcJunction.Branch, QuarterArcJunction.Occurrences, Sketch.CertifyQuarterArcJunctions |
| `profile_junction_line_circle.go` | ErrJunctionWorkLimit, ErrInvalidJunctionContext, RationalBracket, RationalBracket.Bounds, JunctionSourceKind, JunctionLine, JunctionCircle, JunctionArc, JunctionSource |
| `profile_junction_line_circle.go` | LineCircleJunction, LineCircleJunction.Sources, LineCircleJunction.Point, LineCircleJunction.Parameters, Sketch.CertifyLineCircleJunction |
| `profile_junction_line_line.go` | Sketch.CertifyLineLineJunction |
| `profile_set.go` | ErrStaleProfileSet, ProfileSet, Sketch.ProfileSet, ProfileSet.IsStale, ProfileSet.Profiles, ProfileSet.Union |
| `profile_snapshot.go` | ProfileSnapshot, Sketch.ProfileSnapshotContext, ProfileSnapshot.Profiles, ProfileSnapshot.Union, ProfileSnapshot.Authenticate |
| `profile_snapshot_scene.go` | ErrSnapshotScene, ErrSnapshotStale, ErrSnapshotProfile |
| `profile_union.go` | Sketch.UnionProfiles |
| `profiles.go` | ProfileBudget, ProfileLimiter, ProfileBatcher, ErrProfileBudgetExceeded, Profile, Profile.UnionRegionIndices, Profile.Sketch, Profile.Revision, Profile.IsStale, BoundaryEdge, Sketch.Profiles |
| `profiles.go` | Sketch.ProfilesContext, Sketch.ProfilesLinesBounded |
| `profiles_bounded.go` | ProfilesTwoLineCapsBounded, ProfilesTwoRectangleCapsBounded |
| `reference.go` | ErrNotReference, ErrForeignPoint, Sketch.CreateReferencePoint, Sketch.CreateReferenceLine, Sketch.CreateReferenceArc, Sketch.CreateReferenceCircle, Sketch.RefreshReference |
| `reference.go` | Sketch.RefreshReferenceCircle, Sketch.MarkStale |
| `removal.go` | Sketch.RemoveConstraint, Sketch.RemoveEntity, Sketch.RemovePoint |
| `revision.go` | Sketch.Revision |
| `scene_builder.go` | ErrInvalidSceneContext, ErrSceneBuilderClosed, SketchSceneBuilder, World.CreateSketchContext, SketchSceneBuilder.CreatePoint, SketchSceneBuilder.CreateLine, SketchSceneBuilder.CreateCircle |
| `scene_builder.go` | SketchSceneBuilder.CreateArc |
| `scene_builder_reference.go` | SketchSceneBuilder.CreateReferencePoint, SketchSceneBuilder.CreateReferenceLine, SketchSceneBuilder.CreateReferenceArc, SketchSceneBuilder.CreateReferenceCircle |
| `sketch.go` | Sketch, Sketch.Origin, Sketch.Plane, Sketch.World, Sketch.Points, Sketch.Entities, Sketch.Constraints, Sketch.WorldPolyline, Point, Point.IsStale, Point.X, Point.Y, Point.ID, Point.Name, Point.SetName |
| `sketch.go` | Point.IsConstruction, Point.SetConstruction, Point.Geometry, Point.World, Point.WorldErr, Point.DistanceTo, Point.DistanceToLine, Sketch.CreatePoint, Point.MoveTo, Sketch.Fix, Sketch.Unfix |
| `sketch.go` | Point.IsFixed, Sketch.FixEntity, Sketch.UnfixEntity, Sketch.EntityFixed, Entity, Circular, Elliptical, Line, Line.IsConstruction, Line.SetConstruction, Line.IsStale, Line.Geometry, Line.Length |
| `sketch.go` | Line.AngleTo, Sketch.CreateLine, Circle, Circle.IsConstruction, Circle.SetConstruction, Circle.IsStale, Circle.Geometry, Circle.R, Sketch.CreateCircle, Arc, Arc.IsConstruction, Arc.SetConstruction |
| `sketch.go` | Arc.IsStale, Arc.Geometry, Arc.R, Arc.StartAngle, Arc.EndAngle, Arc.Sweep, Arc.CertifiedSpanBounds, Sketch.CreateArc, Ellipse, Ellipse.IsConstruction, Ellipse.SetConstruction, Ellipse.IsStale |
| `sketch.go` | Ellipse.Geometry, Ellipse.Rx, Ellipse.Ry, Ellipse.Rotation, Sketch.CreateEllipse, EllipticalArc, EllipticalArc.IsConstruction, EllipticalArc.SetConstruction, EllipticalArc.IsStale |
| `sketch.go` | EllipticalArc.Geometry, EllipticalArc.Rx, EllipticalArc.Ry, EllipticalArc.Rotation, EllipticalArc.StartParam, EllipticalArc.EndParam, EllipticalArc.Sweep, Sketch.CreateEllipticalArc, Conic |
| `sketch.go` | Conic.IsConstruction, Conic.SetConstruction, Conic.IsStale, Conic.Geometry, Conic.Rho, Conic.Eval, Conic.Polyline, Sketch.CreateConic, ErrNotConverged, ErrForeignEntity |
| `solver.go` | Result, SolveOption, SolveVerifyOption, WithMaxIterations, WithTolerance, WithGoal, Sketch.Solve |
| `solver_rank.go` | Sketch.DOF, Sketch.RedundantConstraints |
| `spline.go` | Spline, Spline.IsConstruction, Spline.SetConstruction, Spline.IsStale, Spline.Geometry, Spline.Eval, Spline.Polyline, Sketch.CreateSpline, ClosedSpline, ClosedSpline.IsConstruction |
| `spline.go` | ClosedSpline.SetConstruction, ClosedSpline.IsStale, ClosedSpline.Geometry, ClosedSpline.Eval, ClosedSpline.Polyline, Sketch.CreateClosedSpline, FitSpline, FitSpline.IsConstruction |
| `spline.go` | FitSpline.SetConstruction, FitSpline.IsStale, FitSpline.Geometry, FitSpline.Eval, FitSpline.Interpolant, FitSpline.Polyline, Sketch.CreateFitSpline |
| `svg.go` | SVGOption, SVGPNGOption, WithMargin, WithStrokeWidth, WithShowPoints, WithPointRadius, WithArcSegments, WithBackground, WithStroke, WithConstruction, WithReference, ErrNonFiniteGeometry, Sketch.SVG |
| `tools.go` | OpenCurve, ErrNoSharedCorner, ErrFilletInfeasible, ErrChamferInfeasible, ErrReferenceGeometry, ErrUnsupportedEntity |
| `tools_corner.go` | Fillet, CreateFillet, Chamfer, CreateChamfer |
| `tools_curve.go` | Break, Trim, TrimCircle, Extend |
| `tools_offset.go` | OffsetGroup, OffsetGroup.Set, CreateOffset |
| `tools_replicate.go` | Mirror, CreateMirror, Pattern, CreatePatternRect, CreatePatternCircular, CreatePatternCircularRing |
| `verify.go` | Status, Underconstrained, FullyConstrained, Overconstrained, Status.String, VerificationReport, ErrUnsolvable, ErrNotFullyConstrained, ErrConflicting, ErrRedundant, ErrStaleReference, ErrBrokenReference |
| `verify.go` | ErrForeignHandle, ErrVerificationIncomplete, ErrConditioningUnmeasured, ErrProfilesUnmeasured, ErrInvalidProfile, ErrInvalidParameter, ErrNearSingular, ErrProbeIncomplete, ErrAmbiguous, Reasons |
| `verify.go` | VerificationReport.Check, VerificationReport.Trustworthy, VerificationReport.Analysed, VerificationReport.ProfilesAnalysed, VerifyOption, WithoutConditioning, WithoutProfiles, WithProbe, Sketch.Verify |
| `world.go` | World, NewWorld, World.Params, World.XY, World.XZ, World.YZ, World.Planes, World.Sketches, World.CreatePlaneFromFrame, World.CreatePlaneFromPoints, World.CreateOffsetPlane, World.CreateSketch |
| `world.go` | World.BindOffsetPlane, World.UnbindOffsetPlane, World.ApplyParameters, WorldVerificationReport, WorldVerificationReport.Trustworthy, World.Verify, World.RemovePlane |
| `geom/arrange.go` | Regions, RegionsBounded, RegionsBoundedSnapshot, RegionsLinesBounded, Option, WithBoundedLimits, WithBatchedCharges, WithVertexMerge, WithSegmentsPerTurn |
| `geom/arrange_budget.go` | ErrUnsupportedLineScene, ErrArrangementLimit |
| `geom/arrange_circle_crossing.go` | LineCircleCrossing, LineArcCrossing, LineArcCrossing.SourceIndices, LineArcCrossing.Point, LineArcCrossing.Branch, LineArcCrossing.SourceCount, LineArcCrossing.SourceBound |
| `geom/arrange_circle_crossing.go` | LineCircleCrossing.SourceIndices, LineCircleCrossing.Point, LineCircleCrossing.Branch, LineCircleCrossing.SourceCount, LineCircleCrossing.SourceBound |
| `geom/arrange_clone.go` | Arrangement.Clone |
| `geom/arrange_line_crossing.go` | LineLineCrossing, LineLineCrossing.SourceIndices, LineLineCrossing.Point |
| `geom/closed_spline.go` | ClosedSpline, ErrTooFewClosedControlPoints, NewClosedSpline, ClosedSpline.Eval, ClosedSpline.Polyline, EvalPeriodicCubicBSpline, EvalPeriodicCubicBSplineDeriv, SamplePeriodicCubicBSpline |
| `geom/doc.go` | Package geom holds context-agnostic 2D geometry: plain [Point], [Line], [Circle] and [Arc] definitions with no notion of a sketch, solver or constraints. |
| `geom/face_graph.go` | FaceOuter, FaceUnknown, WithFaceGraph, FaceGraph, FaceNode, FaceEdge, LoopWalk, LoopDefect, LoopDefectNone, LoopDefectGap, LoopDefectSelfCrossing, LoopDefectInconsistent, LoopDefectSpanBound |
| `geom/face_graph.go` | LoopElement, FaceGraph.WalkLoops, FaceGraph.WalkLoopElements |
| `geom/fillet_curves.go` | CornerFillet, FilletLineArc, FilletArcArc |
| `geom/fit_spline.go` | FitSpline, ErrTooFewFitPoints, NewFitSpline, FitSpline.Endpoints, FitSpline.Eval, FitSpline.Polyline, EvalFitSpline, EvalFitSplineDeriv, SampleFitSpline, FitInterpolant |
| `geom/fit_spline.go` | ErrNonFiniteFitInterpolant, FitSpline.Interpolant, NewFitInterpolant, FitInterpolant.Eval, FitInterpolant.EvalDeriv, FitSpan, FitInterpolant.Spans, ExactFitSpan, FitInterpolant.ExactSpans |
| `geom/fit_spline.go` | FitEvaluator, NewFitEvaluator, FitEvaluator.Eval, FitEvaluator.EvalDeriv |
| `geom/geom.go` | Point, NewPoint, Line, NewLine, Line.Length, Circle, NewCircle, Ellipse, NewEllipse, Arc, NewArc, Arc.Radius, Arc.StartAngle, Arc.EndAngle, Arc.Sweep, EllipticalArc, NewEllipticalArc |
| `geom/geom.go` | EllipticalArc.StartParam, EllipticalArc.EndParam, EllipticalArc.Sweep, EllipticalArc.Endpoints, Conic, NewConic, Conic.Eval, Conic.EvalDeriv |
| `geom/intersect.go` | LineLineIntersection, SegmentIntersection, ClosestPointOnLine, LineCircleIntersections, CircleCircleIntersections, Arc.AngleFromStart, Arc.Contains, LineArcIntersections, CircleArcIntersections |
| `geom/intersect.go` | ArcArcIntersections |
| `geom/loops.go` | Curve, Line.Endpoints, Arc.Endpoints, Conic.Endpoints, Spline.Endpoints, Loop, Loops |
| `geom/measure.go` | Point.DistanceTo, Point.DistanceToLine, Line.AngleTo, Arc.MidAngle, Arc.MidPoint |
| `geom/modify.go` | SplitLineAt, SplitArcAt, SplitCircleAt, ExtendLineTo, Fillet, Chamfer, ArcThroughPoints |
| `geom/nearest.go` | NearestParamPeriodicCubicBSpline, NearestParamFitSpline, NearestParamConic, NearestParamNURBS |
| `geom/nurbs.go` | NURBS, NewNURBS, NURBS.Rational, NURBS.Domain, NURBS.Eval, NURBS.EvalDeriv, NURBS.Endpoints, NURBS.Polyline, NURBS.InteriorKnots, ClampedUniformKnots |
| `geom/rational_arrangement.go` | ExactLimits, ExactUsage, Rational, RationalPoint, RationalLine, RationalLoop, RationalSource, RationalScene, RationalSegment, RationalTriangleScene, RationalEvent, RationalEventRef |
| `geom/rational_arrangement.go` | RationalEventRefKind, RationalEventProvenance, RationalLineInfo, RationalEdgeUse, RationalCycleInfo, RationalBoundaryInfo, RationalEventTriangle, RationalEventEdge |
| `geom/rational_arrangement.go` | RationalEventSegment, ErrExactInvalid, ErrExactLimit, ErrExactBusy, ErrExactClosed, ErrExactOutstanding, ErrExactForeign, ErrExactShortBuffer, ErrExactUnsupportedTopology |
| `geom/rational_arrangement.go` | ExactOperation, NewExactOperation, ExactOperation.Charge, ExactReservation, ExactOperation.Reserve, ExactReservation.Close, ExactOperation.Usage, ExactOperation.Close |
| `geom/rational_arrangement.go` | RationalSnapshot, ExactOperation.NewRationalSnapshot, ExactOperation.NewTriangleSnapshot, RationalSnapshot.Authenticate, RationalSnapshot.AuthenticateTriangle |
| `geom/rational_arrangement.go` | RationalSnapshot.LineCount, RationalSnapshot.ReadLine, RationalSnapshot.SegmentCount, RationalSnapshot.Segment, RationalSnapshot.EventCount, RationalSnapshot.Event |
| `geom/rational_arrangement.go` | RationalSnapshot.Close, RationalSubdivision, RationalPointID, RationalEdge, RationalSnapshot.Subdivide, RationalSubdivision.Counts, RationalSubdivision.Edge, RationalSubdivision.Use |
| `geom/rational_arrangement.go` | RationalSubdivision.Parameters, RationalSubdivision.Point, RationalSubdivision.EventPoint, RationalSubdivision.Close, RationalFaces, RationalFaceID, RationalSubdivision.WalkFaces |
| `geom/rational_arrangement.go` | RationalFaces.Count, RationalFaces.EdgeFaces, RationalFaces.Face, RationalFaces.Edge, RationalFaces.Boundary, RationalFaces.BoundaryEdge, RationalFaces.EventFaces, RationalFaces.Close |
| `geom/rational_arrangement.go` | RationalMembership, RationalFaces.Classify, RationalMembership.Inside, RationalMembership.Close, RationalSelection, RationalMembership.SelectActive, RationalSelection.Selected |
| `geom/rational_arrangement.go` | RationalSelection.EventSelected, RationalSelection.Close |
| `geom/region.go` | Orientation, CW, CCW, BoundaryEdge, BoundaryEdge.LineLineCrossingAtStart, BoundaryEdge.LineLineCrossingAtEnd, BoundaryEdge.LineCircleCrossingAtStart, BoundaryEdge.LineCircleCrossingAtEnd |
| `geom/region.go` | BoundaryEdge.LineArcCrossingAtStart, BoundaryEdge.LineArcCrossingAtEnd, Region, Chain, Arrangement, ClosedCurve |
| `geom/sample.go` | Line.Polyline, Circle.Polyline, Arc.Polyline, EllipticalArc.Polyline, Conic.Polyline, Ellipse.Polyline |
| `geom/spline.go` | Spline, ErrTooFewControlPoints, NewSpline, Spline.Eval, Spline.Polyline, EvalCubicBSpline, SampleCubicBSpline, EvalCubicBSplineDeriv, NearestParamCubicBSpline, ClampedKnots |
| `geom/transform.go` | MirrorPoint, TranslatePoint, RotatePoint |
| `geom/two_convex_line_caps_bounded.go` | RegionsTwoConvexLineCapsBounded |
| `geom/two_rectangles_bounded.go` | RegionsTwoRectangleCapsBounded |
| `param/ast.go` | Expr |
| `param/doc.go` | Package param is a small, self-contained parameter and expression engine. |
| `param/json.go` | Table.MarshalJSON, Table.UnmarshalJSON |
| `param/kind.go` | ErrIncompatibleKind |
| `param/lexer.go` | ParseError, ParseError.Error |
| `param/parser.go` | Parse |
| `param/table.go` | ErrUndefined, ErrCycle, ErrInvalidName, Func, Table, New, Table.Set, Table.SetExpr, Table.SetValue, Table.SetNumber, Table.Get, Table.GetValue, Table.Unit, Table.Eval, Table.EvalValue, Table.Has |
| `param/table.go` | Table.Delete, Table.Names, Table.Source, Table.Dependencies, Table.Validate, Table.SetFunc, Table.SetConst |
| `sketchtest/doc.go` | Package sketchtest provides assertions for tests that use sketch. |
| `sketchtest/numbers.go` | Measures, MeasuresPoint, MeasuresWorldPoint, MeasuresProfileArea, Satisfies |
| `sketchtest/options.go` | Option, Within, WithinRel |
| `sketchtest/profiles.go` | BoundaryPolylineArea, SingleProfile, IsValidProfile, IsCurrentProfile, HasExactCuts |
| `sketchtest/solve.go` | Solve |
| `sketchtest/verify.go` | Verify, IsTrustworthy, HasStatus, HasDOF, FindReasons, HasOnlyReasons, FindConflict, HasFreePoints |
