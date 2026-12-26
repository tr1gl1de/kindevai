import { useId, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Tone } from "./Badge";
import { BareButton } from "./Button";
import { ExternalLink } from "./ExternalLink";

/**
 * A linked task. From the API's LinkedIssue: `id` is its `key` (people read it), never its `id`; it knows only `done`, so
 * the screen derives `tone` (success or neutral) and the translated `state` from that.
 */
export interface RelationNode {
  /** Shown: "KIN-12". */
  id: string;
  title: string;
  /** Its page here, or `href` on another site; without either it is plain text. */
  to?: string;
  href?: string;
  tone?: Tone;
  /** Its state in words. Seen where a person is needed or it failed; the dot's shape tells the rest. */
  state: string;
}

/**
 * What the linked tasks are to this one. The API's link `kind` is the shown task's own role, so the family turns over:
 * `parent` → subtasks, `subtask` → parent, `blocked_by` → blockedBy, `blocks` → blocks, `relates` → related.
 */
export type RelationKind = "parent" | "blockedBy" | "blocks" | "subtasks" | "related";

/** So many of a kind are shown before the rest folds; a rest of one is shown whole ("1 more" saves nothing). */
const SHOWN = 5;

/** A person is needed or it failed: such a task is written out and never folded away. */
const isLoud = ({ tone }: RelationNode) => tone === "warning" || tone === "danger";

/** The tasks of a folded kind, in their order: every loud one, and the first others while there is room. */
function folded(nodes: readonly RelationNode[]) {
  let room = SHOWN - nodes.filter(isLoud).length;
  const shown = nodes.filter((node) => isLoud(node) || room-- > 0);
  return nodes.length - shown.length > 1 ? shown : nodes;
}

type RowAction = (node: RelationNode, kind: RelationKind) => ReactNode;

/**
 * A task among its neighbours (KIN-689), read from the top down along one thin line: what it belongs to and waits for, the
 * task itself, then what waits for it and what it consists of. Draws nothing without links. `action`: a screen's own
 * control at the end of a row (remove the link).
 */
export function RelationTree({ self, parent, blockedBy = [], blocks = [], subtasks = [], related = [], action }: {
  self: { id: string; title: string };
  parent?: RelationNode;
  blockedBy?: readonly RelationNode[];
  blocks?: readonly RelationNode[];
  subtasks?: readonly RelationNode[];
  related?: readonly RelationNode[];
  action?: RowAction;
}) {
  const { t } = useTranslation();
  const groups = (kinds: [RelationKind, readonly RelationNode[]][]) =>
    kinds.filter(([, nodes]) => nodes.length > 0).map(([kind, nodes]) => <Group key={`${self.id}:${kind}`} kind={kind} nodes={nodes} action={action} />);
  const before = groups([["parent", parent ? [parent] : []], ["blockedBy", blockedBy]]);
  const after = groups([["blocks", blocks], ["subtasks", subtasks], ["related", related]]);
  if (before.length + after.length === 0) return null;
  return (
    <div className="relations">
      {/* The stylesheet takes the bullets away, and with them the list for VoiceOver: the role keeps it. */}
      {/* oxlint-disable-next-line jsx-a11y/no-redundant-roles */}
      <ul role="list" className="plain-list relation-tree" aria-label={t("ui.relations.label", { id: self.id })}>
        {before}
        <li className="relation-self" aria-current="true">
          <span className="visually-hidden">{t("ui.relations.self")} </span>
          <span className="relation-id">{self.id}</span> <span className="relation-title" title={self.title}>{self.title}</span>
        </li>
        {after}
      </ul>
    </div>
  );
}

function Group({ kind, nodes, action }: { kind: RelationKind; nodes: readonly RelationNode[]; action?: RowAction }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const id = useId();
  const name = t(`ui.relations.${kind}`);
  const short = folded(nodes);
  const hidden = nodes.length - short.length;
  const toggle = open ? t("ui.showFewer") : t("ui.relations.more", { n: hidden });
  return (
    <li className="relation-group">
      <span id={id} className="relation-kind">{name}</span>
      <div className="relation-nodes">
        {/* oxlint-disable-next-line jsx-a11y/no-redundant-roles */}
        <ul role="list" className="plain-list" aria-labelledby={id}>
          {(open ? nodes : short).map((node) => <Row key={node.id} node={node} action={action?.(node, kind)} />)}
        </ul>
        {hidden > 0 && (
          <BareButton className="relation-more" aria-expanded={open} aria-label={`${toggle}: ${name}`} onClick={() => setOpen(!open)}>
            {toggle}
          </BareButton>
        )}
      </div>
    </li>
  );
}

function Row({ node, action }: { node: RelationNode; action: ReactNode }) {
  const { id, title, to, href, tone = "neutral", state } = node;
  const text = <><span className="relation-id">{id}</span> <span className="relation-title" title={title}>{title}</span></>;
  return (
    <li className="relation-node">
      <i className="relation-dot" data-tone={tone} title={state} aria-hidden="true" />
      {to ? <Link to={to}>{text}</Link> : href ? <ExternalLink href={href}>{text}</ExternalLink> : <span className="relation-text">{text}</span>}
      <span className={isLoud(node) ? "relation-state" : "visually-hidden"}>{state}</span>
      {action}
    </li>
  );
}
