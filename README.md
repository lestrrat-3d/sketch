# sketch

[![DeepWiki](https://img.shields.io/badge/DeepWiki-lestrrat--3d%2Fsketch-blue.svg?logo=data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAACwAAAAyCAYAAAAnWDnqAAAAAXNSR0IArs4c6QAAA05JREFUaEPtmUtyEzEQhtWTQyQLHNak2AB7ZnyXZMEjXMGeK/AIi+QuHrMnbChYY7MIh8g01fJoopFb0uhhEqqcbWTp06/uv1saEDv4O3n3dV60RfP947Mm9/SQc0ICFQgzfc4CYZoTPAswgSJCCUJUnAAoRHOAUOcATwbmVLWdGoH//PB8mnKqScAhsD0kYP3j/Yt5LPQe2KvcXmGvRHcDnpxfL2zOYJ1mFwrryWTz0advv1Ut4CJgf5uhDuDj5eUcAUoahrdY/56ebRWeraTjMt/00Sh3UDtjgHtQNHwcRGOC98BJEAEymycmYcWwOprTgcB6VZ5JK5TAJ+fXGLBm3FDAmn6oPPjR4rKCAoJCal2eAiQp2x0vxTPB3ALO2CRkwmDy5WohzBDwSEFKRwPbknEggCPB/imwrycgxX2NzoMCHhPkDwqYMr9tRcP5qNrMZHkVnOjRMWwLCcr8ohBVb1OMjxLwGCvjTikrsBOiA6fNyCrm8V1rP93iVPpwaE+gO0SsWmPiXB+jikdf6SizrT5qKasx5j8ABbHpFTx+vFXp9EnYQmLx02h1QTTrl6eDqxLnGjporxl3NL3agEvXdT0WmEost648sQOYAeJS9Q7bfUVoMGnjo4AZdUMQku50McDcMWcBPvr0SzbTAFDfvJqwLzgxwATnCgnp4wDl6Aa+Ax283gghmj+vj7feE2KBBRMW3FzOpLOADl0Isb5587h/U4gGvkt5v60Z1VLG8BhYjbzRwyQZemwAd6cCR5/XFWLYZRIMpX39AR0tjaGGiGzLVyhse5C9RKC6ai42ppWPKiBagOvaYk8lO7DajerabOZP46Lby5wKjw1HCRx7p9sVMOWGzb/vA1hwiWc6jm3MvQDTogQkiqIhJV0nBQBTU+3okKCFDy9WwferkHjtxib7t3xIUQtHxnIwtx4mpg26/HfwVNVDb4oI9RHmx5WGelRVlrtiw43zboCLaxv46AZeB3IlTkwouebTr1y2NjSpHz68WNFjHvupy3q8TFn3Hos2IAk4Ju5dCo8B3wP7VPr/FGaKiG+T+v+TQqIrOqMTL1VdWV1DdmcbO8KXBz6esmYWYKPwDL5b5FA1a0hwapHiom0r/cKaoqr+27/XcrS5UwSMbQAAAABJRU5ErkJggg==)](https://deepwiki.com/lestrrat-3d/sketch)

<p align="center">
  <img src="docs/images/banner.gif"
       alt="The sketch wordmark and tagline appear from left to right over a CAD grid, then clear and repeat"
       width="640">
</p>

A standalone, fully programmable **headless parametric 2D sketch engine** for
Go, in the spirit of the sketch environment in Autodesk Fusion.

You build geometry — points, lines, circles, arcs, ellipses, splines — in code,
tie it together with geometric and dimensional **constraints**, and a numerical
solver moves the geometry so that every constraint is satisfied at once. Because
dimensions are ordinary editable values, sketches are fully parametric: change a
dimension, re-solve, and the geometry updates.

## Why this exists

This engine is built to be **driven by an AI agent as a verification step
before it acts on real CAD software**. Constraint sketching is easy to get
subtly wrong — an under- or over-constrained profile, a configuration that can
flip, a dimension that doesn't resolve as intended.

Rather than discover that inside Fusion *after* committing to an operation, an
agent can reproduce the sketch here first and check it programmatically: Does it
fully constrain (`DOF == 0`)? Are any constraints redundant or conflicting? Does
it admit more than one valid configuration?

Only once the sketch is proven sound does the agent carry the plan into the CAD
package — and the SVG/PNG exporters let an agent or human eyeball the result
along the way.

## Features

* **Levenberg–Marquardt constraint solver** with degrees-of-freedom and
  redundancy analysis.
* **A rich, Fusion-like constraint set** — coincidence, tangency, parallel,
  perpendicular, symmetry, equality and more — plus dimensional constraints
  that are editable and fully parametric.
* **Sketch-modification tools** — trim/extend/break, fillet/chamfer, mirror,
  rectangular/circular patterns, and offset — on committed geometry.
* **Verification diagnostics** — redundant/conflicting constraint detection,
  free-DOF attribution, over-constraint rejection, and a multi-solution
  ambiguity probe.
* **Certified solve** — `Sketch.Enclose` returns outward-rounded intervals
  that contain the exact solution of a point-and-line sketch, proves the
  solution is the only one in its box, and follows it across a range of a
  driving dimension, or refuses with a named cause.
* **Units of measure and expression-driven dimensions** — typed units and a
  parameter/expression engine, so a single parameter can drive a whole sketch.
* **Profile (closed-region) detection** with exact areas and hole nesting.
* **Export** to **SVG** and **PNG** — optionally **annotated** with dimensions,
  constraint glyphs, degree-of-freedom coloring, conflict highlighting and a
  verification badge (see the Gallery) — plus **DXF** R12 (CAD interchange) and
  **JSON** (lossless save / load round-trip).
* **Pure Go, minimal dependencies.** The production runtime depends only on the
  standard library plus `github.com/lestrrat-go/option/v3` (functional options),
  `github.com/lestrrat-3d/r3` (3D coordinate math) and
  `github.com/lestrrat-3d/units` (units of measure); the `geom` subpackage is
  standard-library-only and `param` adds only `units`, so both stay
  independently extractable.

```go
import "github.com/lestrrat-3d/sketch"
```

## Gallery

The exporters render **annotated** SVG, so you can *see* a sketch's constraints
and — the point of the engine — its verification state, not just its geometry.
Every image below is generated from a compiled builder by
`internal/cmd/genimages` and kept in sync by a test. Pass the `With…` options
(`WithDimensions`, `WithConstraints`, `WithDOFColoring`, `WithConflicts`,
`WithStatusBadge`, `WithProfileFill`, `WithLabels`) to `SVG`/`PNG`; all default
off. `WithLabels` writes the optional names points and entities carry onto the
drawing — a point's upright, an entity's italic — and searches for a spot for
each one that is clear of the geometry and of the other names. Where position
alone cannot say which vertex a name belongs to, the name is underlined and
carries an arrow to its own point, so a sketch reasoned about as "A to B" says
which point is which. The gallery also renders
"windowed" — `WithFrame` draws a border and `WithGrid` lays
a coordinate grid behind the sketch; a framed render always carries a small
`github.com/lestrrat-3d/sketch` provenance footer.

The masthead GIF uses the same Sketch-generated geometry as `banner.svg`.
Regenerate it with `go run ./internal/cmd/genimages banner-gif docs/images/banner.gif`.
This command requires ffmpeg with SVG decoding.

**Constraints and dimensions** — geometric-constraint glyphs (H/V = horizontal
/ vertical, ∥ = parallel, ⊥ = perpendicular) and CAD-style dimensions with
arrowheads and units:

![A grounded rectangle with horizontal, vertical, parallel and perpendicular constraint glyphs on its sides and width and height dimension lines labelled in millimetres](docs/images/quickstart.svg)

**Degrees of freedom** — the headline verification cue. Geometry that is not
fully constrained is blue and hollow; fully constrained geometry is black; the
grounded anchor point is a green square, so the sketch's tie to the origin is
visible. A status badge reports the DOF count and constraint state:

| Under-constrained (a free corner) | Fully constrained |
|---|---|
| ![A rectangle whose top edge and corners are blue and hollow because they still have free degrees of freedom, with the grounded origin corner shown as a green square, and a badge reading DOF 3, underconstrained](docs/images/dof-underconstrained.svg) | ![The same rectangle fully constrained: every edge black and every corner a black dot except the grounded origin corner, which is a green square, with a badge reading DOF 0, fully constrained](docs/images/dof-constrained.svg) |

**Conflicting constraints** — the same right triangle, dimensioned two ways. Its
legs are 400 and 300, so its hypotenuse is 500. Dimension the hypotenuse 500 and
everything agrees; dimension it 600 and the constraints can no longer all hold —
the over-specified dimension is flagged in red and the badge reports the sketch
is unsolvable:

| Consistent (solves) | Conflicting (unsolvable) |
|---|---|
| ![A 400 by 300 right triangle with its hypotenuse dimensioned 500 mm, every edge black because the sketch is fully constrained, with a badge reading DOF 0, fully constrained, solvable true](docs/images/conflict-valid.svg) | ![The same 400 by 300 right triangle but with its hypotenuse dimensioned 600 mm and drawn in red because that length conflicts with the two legs, with a badge reading DOF 0, overconstrained, solvable false](docs/images/conflict.svg) |

**Parametric** — dimensions are editable values; change one and re-solve and
everything driven by it follows:

| width = 120 mm | width = 200 mm |
|---|---|
| ![A plate with a centered circular hole dimensioned at width 120 millimetres](docs/images/parametric-before.svg) | ![The same plate re-solved at width 200 millimetres, larger, with the hole still centered and proportional](docs/images/parametric-after.svg) |

**Modification tools** — trim, fillet, chamfer, mirror, pattern and offset run
on committed geometry. A fillet, for example, replaces a sharp corner with a
tangent arc:

| Before | After (corner filleted) |
|---|---|
| ![A plain rectangle with sharp corners](docs/images/fillet-before.svg) | ![The same rectangle with one corner rounded off by a tangent fillet arc](docs/images/fillet-after.svg) |

**Regular polygon** — a hexagon whose equal-length side and equal-spoke
constraints (the `=` glyphs) hold its regularity, then grounded to **DOF 0**: a
fixed center pins position, a horizontal construction diagonal pins rotation, and
a circumradius dimension pins size. Every edge is black (fully constrained) and
the badge confirms it:

![A regular hexagon rendered fully constrained: black edges, equal-length glyphs on the sides, equal construction spokes, a dashed horizontal diagonal carrying an H constraint glyph, and a badge reading DOF 0, fully constrained](docs/images/hexagon.svg)

## Quick start

You author geometry directly on the sketch from points: `s.CreatePoint(x, y)`
returns a solver-bound `*sketch.Point`, and the curve builders
(`s.CreateLine`/`CreateCircle`/`CreateArc`/`CreateEllipse`/`CreateSpline`) take those points.
Topology is expressed by sharing a point — the corner where two lines meet is
literally one `*Point`. Constrain the geometry, solve, edit a dimension, and
re-solve.

<!-- INCLUDE(examples/sketch_readme_example_test.go) -->
```go
package examples_test

import (
  "context"
  "fmt"

  "github.com/lestrrat-3d/sketch"
)

// Example_sketch_quickstart builds an axis-aligned rectangle entirely from
// constraints, edits one dimension and re-solves, then exports the result. It
// is the smallest end-to-end taste of the engine: author geometry from points,
// constrain it, solve, edit, re-solve, export.
func Example_sketch_quickstart() {
  w := sketch.NewWorld()
  s, _ := w.CreateSketch(w.XY())

  // Four corners as rough initial guesses; the solver finds the exact spots.
  // Sharing a *Point between two lines is what makes a corner a corner.
  a := s.CreatePoint(0, 0)
  b := s.CreatePoint(18, 2)
  c := s.CreatePoint(17, 11)
  d := s.CreatePoint(1, 13)

  ab := s.CreateLine(a, b)
  bc := s.CreateLine(b, c)
  dc := s.CreateLine(d, c)
  ad := s.CreateLine(a, d)

  // Ground one corner at the origin so the sketch can't float away.
  a.MoveTo(0, 0)
  s.Fix(a)

  // Axis-align the four sides.
  s.AddConstraint(
    sketch.NewHorizontal(ab),
    sketch.NewHorizontal(dc),
    sketch.NewVertical(ad),
    sketch.NewVertical(bc),
  )

  // Driving dimensions: editable values that make the sketch parametric.
  width := sketch.NewDistance(a, b, 20)
  height := sketch.NewDistance(a, d, 12)
  s.AddConstraint(width, height)

  res, err := s.Solve(context.Background())
  if err != nil {
    fmt.Printf("failed to solve: %s\n", err)
    return
  }
  fmt.Printf("DOF=%d b=(%.0f,%.0f) c=(%.0f,%.0f) d=(%.0f,%.0f)\n",
    res.DOF, b.X(), b.Y(), c.X(), c.Y(), d.X(), d.Y())

  // Edit a dimension and re-solve: the rectangle becomes 35 x 12.
  width.Set(35)
  if _, err := s.Solve(context.Background()); err != nil {
    fmt.Printf("failed to re-solve: %s\n", err)
    return
  }
  fmt.Printf("after width.Set(35): b=(%.0f,%.0f) c=(%.0f,%.0f)\n",
    b.X(), b.Y(), c.X(), c.Y())

  // Export the solved sketch in several formats.
  svg, err := s.SVG()
  if err != nil {
    fmt.Printf("failed to render SVG: %s\n", err)
    return
  }
  dxf, err := s.DXF()
  if err != nil {
    fmt.Printf("failed to render DXF: %s\n", err)
    return
  }
  data, err := s.MarshalJSON()
  if err != nil {
    fmt.Printf("failed to marshal JSON: %s\n", err)
    return
  }
  fmt.Printf("exports non-empty: svg=%t dxf=%t json=%t\n", len(svg) > 0, len(dxf) > 0, len(data) > 0)

  // Output:
  // DOF=0 b=(20,0) c=(20,12) d=(0,12)
  // after width.Set(35): b=(35,0) c=(35,12)
  // exports non-empty: svg=true dxf=true json=true
}
```
source: [examples/sketch_readme_example_test.go](examples/sketch_readme_example_test.go)
<!-- END INCLUDE -->

The code blocks in this README are embedded from compiled, `go test`-verified
examples. For more worked programs — a constraint-built hexagon, a parametric
plate, a parametric fillet, an ambiguity probe — browse the
[`examples`](examples) package.

## Documentation

Task-focused guides live in [`docs/guide`](docs/guide):

* [Geometry](docs/guide/geometry.md) — builders, grounding, construction
  geometry, compound shapes, the `geom` shaping toolkit, and removal.
* [Constraints](docs/guide/constraints.md) — the geometric and dimensional
  constraint set, sign conventions, driven dimensions, and introspection/naming.
* [Units & parameters](docs/guide/units-and-parameters.md) — typed units and the
  expression engine that lets one parameter drive a whole sketch.
* [Profiles](docs/guide/profiles.md) — closed-region detection with exact areas
  and hole nesting.
* [Solving & goals](docs/guide/solving.md) — running the solver, reading its
  report, verification, interactive drag goals, and how the solver works.

The full API reference is on
[pkg.go.dev](https://pkg.go.dev/github.com/lestrrat-3d/sketch). Design notes and
engine internals are in [`docs`](docs).

## License

This software, including its source code, is **source-available** and is licensed under the
[PolyForm Noncommercial License 1.0.0](LICENSE).

* **Noncommercial use is free.** Individuals, hobby and personal projects,
  research, education, nonprofits, and government may use, modify, and
  redistribute it at no cost, subject to the license terms.
* **Commercial / business use requires a separate license.** Any use by or for
  a business, including internal business use, or for commercial advantage,
  needs a separate commercial license from the copyright holder, unless the
  noncommercial license permits it.
* **A free copy grants no commercial permission.** Downloading, installing, or
  copying the software at no charge does not permit commercial use.
* **To obtain a commercial license,** contact the author on Bluesky
  at [@lestrrat.bsky.social](https://bsky.app/profile/lestrrat.bsky.social).

### Contributions

This repository does **not** accept external pull requests.
