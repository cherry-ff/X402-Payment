from dataclasses import dataclass
from typing import Protocol


@dataclass(slots=True)
class ApprovalDecision:
    approved: bool
    reason: str = ""


class Approver(Protocol):
    def approve(self, prompt: str) -> ApprovalDecision: ...


class CLIApprover:
    """Phase 1 Python demo approver. Replace with real UI or agent callback later."""

    def approve(self, prompt: str) -> ApprovalDecision:
        answer = input(f"{prompt} [y/N]: ").strip().lower()
        return ApprovalDecision(approved=answer in {"y", "yes"})


@dataclass(slots=True)
class StaticApprover:
    approved: bool = True
    reason: str = ""

    def approve(self, prompt: str) -> ApprovalDecision:
        _ = prompt
        return ApprovalDecision(approved=self.approved, reason=self.reason)
