// File GraphView.tsx renders an interactive dependency and 1-hop call graph
// using @xyflow/react and dagre for automatic layout.
//
// - In "overview" scope, nodes are project parts/folders connected by solid
//   `certain` cross-part dependency edges, with a LR/TB direction toggle.
// - In "symbol" scope, callers sit on the left, the selected symbol sits in the
//   center, and callees sit on the right, with solid `certain` and dashed
//   `likely` edge lines and confidence labels.
// Clicking any node navigates to that part (`?part=...`) or symbol (`?symbol=...`).

import { useEffect, useMemo, useState } from 'react';
import dagre from 'dagre';
import {
  Background,
  Controls,
  Handle,
  MarkerType,
  Position,
  ReactFlow,
  ReactFlowProvider,
  useNodesInitialized,
  useReactFlow,
  type Edge,
  type Node,
  type NodeProps,
} from '@xyflow/react';
import '@xyflow/react/dist/style.css';

// GraphNodePayload mirrors the JSON node returned by GET /api/graph.
interface GraphNodePayload {
  id: string;
  label: string;
  kind: string;
  path: string;
  count?: number;
  line?: number;
  role?: 'center' | 'caller' | 'callee';
  target_id?: number;
}

// GraphEdgePayload mirrors the JSON edge returned by GET /api/graph.
interface GraphEdgePayload {
  id: string;
  source: string;
  target: string;
  confidence: 'certain' | 'likely';
  weight?: number;
}

interface GraphResponse {
  scope: 'overview' | 'symbol';
  nodes: GraphNodePayload[];
  edges: GraphEdgePayload[];
}

type LayoutDirection = 'LR' | 'TB';

interface DocuNodeData extends Record<string, unknown> {
  label: string;
  kind: string;
  path: string;
  count?: number;
  line?: number;
  role?: 'center' | 'caller' | 'callee';
  targetId?: number;
  direction: LayoutDirection;
  clickable: boolean;
}

type DocuNode = Node<DocuNodeData, 'docuNode'>;

const NODE_WIDTH = 220;
const NODE_HEIGHT = 54;

// shortKind maps verbose backend kinds to compact node badges.
function shortKind(kind: string): string {
  if (kind === 'function') return 'func';
  return kind || 'symbol';
}

// DocuMindNode renders one part or symbol card with its kind badge and a native
// title tooltip displaying the full file path (and line when present) on hover.
function DocuMindNode({ data }: NodeProps<DocuNode>) {
  const isLR = data.direction === 'LR';
  const hoverText = data.line
    ? `${data.path}:${data.line}`
    : data.count !== undefined
      ? `${data.path} (${data.count} ${data.count === 1 ? 'file' : 'files'})`
      : data.path;
  const classes = [
    'graph-node',
    data.role ? `graph-node-${data.role}` : '',
    data.clickable ? 'graph-node-clickable' : '',
  ]
    .filter(Boolean)
    .join(' ');

  return (
    <div className={classes} title={hoverText}>
      <Handle
        type="target"
        position={isLR ? Position.Left : Position.Top}
        className="graph-handle"
      />
      <div className="graph-node-inner">
        <span className="graph-node-label">{data.label}</span>
        <span className="graph-node-badges">
          {data.count !== undefined && (
            <span className="graph-node-count">{data.count}</span>
          )}
          <span className="graph-node-kind">{shortKind(data.kind)}</span>
        </span>
      </div>
      <Handle
        type="source"
        position={isLR ? Position.Right : Position.Bottom}
        className="graph-handle"
      />
    </div>
  );
}

const nodeTypes = { docuNode: DocuMindNode };

// layoutWithDagre computes non-overlapping top-left coordinates for React Flow
// from dagre's center-based node positions.
function layoutWithDagre(
  scope: 'overview' | 'symbol',
  rawNodes: GraphNodePayload[],
  rawEdges: GraphEdgePayload[],
  direction: LayoutDirection,
): { nodes: DocuNode[]; edges: Edge[] } {
  const g = new dagre.graphlib.Graph();
  g.setDefaultEdgeLabel(() => ({}));
  g.setGraph({
    rankdir: direction,
    nodesep: 28,
    ranksep: direction === 'LR' ? 96 : 64,
    marginx: 24,
    marginy: 24,
  });

  for (const n of rawNodes) {
    g.setNode(n.id, { width: NODE_WIDTH, height: NODE_HEIGHT });
  }
  for (const e of rawEdges) {
    if (e.source !== e.target) {
      g.setEdge(e.source, e.target);
    }
  }
  dagre.layout(g);

  const nodes: DocuNode[] = rawNodes.map((n) => {
    const pos = g.node(n.id);
    const clickable = n.kind === 'part' || Boolean(n.target_id && n.target_id > 0);
    return {
      id: n.id,
      type: 'docuNode',
      position: {
        // Convert dagre center coordinates to React Flow top-left coordinates.
        x: (pos?.x ?? 0) - NODE_WIDTH / 2,
        y: (pos?.y ?? 0) - NODE_HEIGHT / 2,
      },
      data: {
        label: n.label,
        kind: n.kind,
        path: n.path,
        count: n.count,
        line: n.line,
        role: n.role,
        targetId: n.target_id,
        direction,
        clickable,
      },
    };
  });

  const edges: Edge[] = rawEdges.map((e) => {
    const isLikely = e.confidence === 'likely';
    const stroke = isLikely ? 'var(--likely-fg)' : 'var(--certain-fg)';
    // On overview edges, show call weight only when weight > 1.
    // On symbol ego graphs, show the certainty label (certain / likely).
    const label =
      scope === 'overview'
        ? e.weight && e.weight > 1
          ? String(e.weight)
          : undefined
        : e.confidence;

    return {
      id: e.id,
      source: e.source,
      target: e.target,
      type: 'smoothstep',
      label,
      labelStyle: {
        fill: stroke,
        fontSize: 10,
        fontWeight: 700,
      },
      labelBgStyle: {
        fill: 'var(--surface)',
        fillOpacity: 0.92,
      },
      labelBgPadding: [4, 2] as [number, number],
      style: {
        stroke,
        strokeWidth: 1.75,
        strokeDasharray: isLikely ? '6 4' : undefined,
      },
      markerEnd: {
        type: MarkerType.ArrowClosed,
        color: stroke,
        width: 14,
        height: 14,
      },
    };
  });

  return { nodes, edges };
}

// GraphCanvas wraps ReactFlow inside ReactFlowProvider so the toolbar's Fit View
// button can invoke fitView() programmatically.
function GraphCanvas({
  nodes,
  edges,
  direction,
  onToggleDirection,
  showDirectionToggle,
  onNodeSelect,
}: {
  nodes: DocuNode[];
  edges: Edge[];
  direction: LayoutDirection;
  onToggleDirection: () => void;
  showDirectionToggle: boolean;
  onNodeSelect: (node: DocuNode) => void;
}) {
  const { fitView } = useReactFlow();
  const nodesInitialized = useNodesInitialized();

  // Re-fit smoothly once React Flow measures node dimensions or when the
  // graph data / layout direction changes so outer nodes are never clipped.
  useEffect(() => {
    if (!nodesInitialized) return;
    const id = window.requestAnimationFrame(() => {
      void fitView({ padding: 0.18, duration: 160 });
    });
    return () => window.cancelAnimationFrame(id);
  }, [nodesInitialized, nodes, edges, direction, fitView]);

  return (
    <div className="graph-shell">
      <div className="graph-toolbar">
        <div className="graph-legend">
          <span className="legend-item">
            <span className="legend-line legend-solid" />
            certain
          </span>
          <span className="legend-item">
            <span className="legend-line legend-dashed" />
            likely
          </span>
        </div>
        <div className="graph-actions">
          {showDirectionToggle && (
            <button
              type="button"
              className="graph-btn"
              onClick={onToggleDirection}
              title="Toggle layout direction"
            >
              Layout: {direction}
            </button>
          )}
          <button
            type="button"
            className="graph-btn"
            onClick={() => void fitView({ padding: 0.18, duration: 200 })}
          >
            Fit View
          </button>
        </div>
      </div>

      <div className="graph-canvas">
        <ReactFlow
          nodes={nodes}
          edges={edges}
          nodeTypes={nodeTypes}
          fitView
          fitViewOptions={{ padding: 0.18 }}
          minZoom={0.15}
          maxZoom={2}
          nodesDraggable={false}
          nodesConnectable={false}
          elementsSelectable={false}
          proOptions={{ hideAttribution: true }}
          onNodeClick={(_event, node) => onNodeSelect(node as DocuNode)}
        >
          <Background gap={20} size={1} />
          <Controls showInteractive={false} />
        </ReactFlow>
      </div>
    </div>
  );
}

// GraphView fetches /api/graph for either the project overview dependency map
// or a symbol's 1-hop ego graph and renders it interactively.
export function GraphView({
  scope,
  symbolId,
  onOpenPart,
  onOpenSymbol,
}: {
  scope: 'overview' | 'symbol';
  symbolId?: string;
  onOpenPart: (partPath: string) => void;
  onOpenSymbol: (id: string) => void;
}) {
  const [data, setData] = useState<GraphResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [direction, setDirection] = useState<LayoutDirection>('LR');

  // Always lay out symbol 1-hop graphs left-to-right (callers -> center -> callees).
  const activeDirection: LayoutDirection = scope === 'symbol' ? 'LR' : direction;

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');

    const url =
      scope === 'overview'
        ? '/api/graph?scope=overview'
        : `/api/graph?scope=symbol&id=${encodeURIComponent(symbolId ?? '')}`;

    fetch(url)
      .then(async (res) => {
        if (!res.ok) {
          throw new Error(`HTTP ${res.status}`);
        }
        return res.json() as Promise<GraphResponse>;
      })
      .then((payload) => {
        if (!cancelled) {
          setData(payload);
          setLoading(false);
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setData(null);
          setError(`Could not load graph: ${err.message}`);
          setLoading(false);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [scope, symbolId]);

  const layout = useMemo(() => {
    if (!data || data.nodes.length === 0) {
      return { nodes: [] as DocuNode[], edges: [] as Edge[] };
    }
    return layoutWithDagre(scope, data.nodes, data.edges, activeDirection);
  }, [scope, data, activeDirection]);

  if (loading) {
    return <p className="empty-note">Loading graph…</p>;
  }
  if (error) {
    return <div className="error-banner">{error}</div>;
  }
  if (!data || data.nodes.length === 0) {
    return <p className="empty-note">No graph nodes available.</p>;
  }

  return (
    <ReactFlowProvider>
      <GraphCanvas
        nodes={layout.nodes}
        edges={layout.edges}
        direction={activeDirection}
        onToggleDirection={() => setDirection((d) => (d === 'LR' ? 'TB' : 'LR'))}
        showDirectionToggle={scope === 'overview'}
        onNodeSelect={(node) => {
          if (node.data.kind === 'part') {
            onOpenPart(node.data.path);
          } else if (node.data.targetId && node.data.targetId > 0) {
            onOpenSymbol(String(node.data.targetId));
          }
        }}
      />
    </ReactFlowProvider>
  );
}
