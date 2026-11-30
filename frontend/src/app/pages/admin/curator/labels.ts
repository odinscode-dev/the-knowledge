import type { BadgeStatus } from "@odinscode/carbide-ng-core";
import type { MessageKey } from "../../../i18n/translate";
import type { CuratorGapOutcome, CuratorKind, CuratorSeverity } from "../schemas";

/** The name of each check the curator makes. */
export const KIND_LABELS: Record<CuratorKind, MessageKey> = {
  no_chunks: "curator.kind.no_chunks",
  no_department: "curator.kind.no_department",
  expired: "curator.kind.expired",
  broken_reference: "curator.kind.broken_reference",
  reference_to_invalid: "curator.kind.reference_to_invalid",
  malformed_reference: "curator.kind.malformed_reference",
  no_relations: "curator.kind.no_relations",
  expiring: "curator.kind.expiring",
  stale_pending: "curator.kind.stale_pending",
  stale_rejected: "curator.kind.stale_rejected",
  too_large: "curator.kind.too_large",
  chunks_at_limit: "curator.kind.chunks_at_limit",
  heading_only: "curator.kind.heading_only",
  torn_intro: "curator.kind.torn_intro",
  legacy_reference: "curator.kind.legacy_reference",
  duplicate_candidate: "curator.kind.duplicate_candidate",
  seed_outdated: "curator.kind.seed_outdated",
};

export const SEVERITY_LABELS: Record<CuratorSeverity, MessageKey> = {
  high: "curator.severity.high",
  medium: "curator.severity.medium",
  low: "curator.severity.low",
};

export const SEVERITY_BADGE: Record<CuratorSeverity, BadgeStatus> = {
  high: "negative",
  medium: "critical",
  low: "neutral",
};

export const OUTCOME_LABELS: Record<CuratorGapOutcome, MessageKey> = {
  gap: "curator.gaps.outcome.gap",
  findability: "curator.gaps.outcome.findability",
  ignore: "curator.gaps.outcome.ignore",
};

export const OUTCOME_HINTS: Record<CuratorGapOutcome, MessageKey> = {
  gap: "curator.gaps.outcomeHint.gap",
  findability: "curator.gaps.outcomeHint.findability",
  ignore: "curator.gaps.outcomeHint.ignore",
};

export const OUTCOME_BADGE: Record<CuratorGapOutcome, BadgeStatus> = {
  gap: "critical",
  findability: "info",
  ignore: "neutral",
};
