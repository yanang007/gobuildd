English | [简体中文](STYLE.zh-CN.md)

# GoBuild.d illustration style guide

Use simple geometry for technical concepts and the Gopher’s gestures and props to show what is happening. Focus each illustration on one action and choose only the elements it needs.

## Visual style

- **Outlines** · Use flat vector shapes, rounded corners, smooth curves and distinct blocks of color. Give the mascot and props bold navy outlines. Make internal connectors slightly thinner.
- **Depth** · Use subtle gradients for shading. Keep the recognizable silhouette of each prop and use two or three colored faces. Omit realistic textures, mechanical detail and strong reflections.
- **Composition** · Use a transparent square canvas for homepage illustrations. Direct the Gopher’s gaze, gesture or prop toward the focal point. Leave enough space between shapes to keep the action and arrow directions clear at thumbnail size.
- **Text** · Keep titles, captions, wordmarks and watermarks out of the artwork. Share the artwork across languages and provide descriptions and alt text on the page.

## Palette

| Purpose | Reference colors |
| --- | --- |
| Primary shapes, rims and connectors | Royal blue `#2365F5` → bright blue `#1299FC` → cyan `#23D8E6` |
| Outlines, pupils and nose | Deep navy `#061E35` |
| Build nodes and dark props | `#284D75` → `#172F50` |
| Interior surfaces and highlights | White `#FFFFFF` or pale blue `#F3FAFF` |
| Gopher body | `#76EDFB` → `#48D3F1` → `#1BADD9` |
| Gopher muzzle, paws and feet | Cream `#FFEAC1` → `#FFCE81` |
| Ready or complete | Bright green `#61E881` with a status light or checkmark |
| Input, waiting or a point of interest | Warm orange `#FF9500`, used sparingly |

## Core elements

| Element | Shape and meaning |
| --- | --- |
| Gopher | A cyan pear-shaped body, round ears, large white eyes with small dark pupils, a small dark nose, cream muzzle, two white front teeth and short limbs. Keep facial proportions consistent. Express intent through posture and gaze. |
| Build node | A white hammer inside a rounded navy rectangle. Add a divider and green status lights where space permits. Relative size can suggest computing capacity. |
| Parcel | A cardboard box with packing tape and visible folded faces represents a software package. To distinguish input from output, use orange for source code and blue with a green checkmark for a compiled artifact. |
| Cache | Stacked blue diamond tiles suggest storage. A white lightning bolt signals fast reuse. |
| Trace | A rounded bar represents a duration and a diamond marks an event. Horizontal position shows start time and bar length shows elapsed time. |
| Connections and branches | Lines show relationships and arrows show direction. A chain represents sequential work. Branches represent work that can run in parallel. |
| Props | Choose an object that clarifies the action, such as a magnifying glass or baton. Preserve its distinctive silhouette and keep the key information visible. |
