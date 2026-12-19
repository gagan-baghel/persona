// The repository providers' own marks, used as they come (CLAUDE.md: brand marks are not redrawn): GitHub's from
// Primer's Octicons as a template (one color, drawn in the text color so it reads in light and dark), GitLab's the
// Simple Icons trace (CC0) in GitLab's orange. The names and marks belong to their owners; they only say which
// provider a saved repository lives on. A custom source has no mark of its own here: extensions get the extension
// glyph and node adapters get the computer glyph in the secondary text color, with their name in text beside it.
import githubMark from "./brands/github.svg";
import gitlabMark from "./brands/gitlab.svg";
import { Icon } from "./icons";

/** `size` is the box the mark is drawn in, the same small scale as the stroke icons beside it. */
export function RepositoryMark({ provider, size = 14, className = "" }: { provider: string; size?: number; className?: string }) {
  if (provider === "github") {
    const mask = `url("${githubMark}") center / contain no-repeat`;
    return <span aria-hidden data-repository-mark="github" className={`inline-block shrink-0 bg-ink ${className}`}
      style={{ width: size, height: size, mask, WebkitMask: mask }} />;
  }
  if (provider === "gitlab") {
    // in the same box as the icons beside it, at the share a square mark takes (AgentMark's `fit`, 0.88–0.92: a square
    // mark drawn edge to edge looks bigger than a round one or a line icon)
    const px = Math.round(size * 0.92);
    return <span aria-hidden data-repository-mark="gitlab" className={`inline-flex shrink-0 items-center justify-center ${className}`} style={{ width: size, height: size }}>
      <img src={gitlabMark} alt="" width={px} height={px} style={{ width: px, height: px }} />
    </span>;
  }
  if (provider.startsWith("ext:")) {
    return <span aria-hidden data-repository-mark="extension" className={`inline-flex shrink-0 text-ink-2 ${className}`}>
      <Icon name="extension" size={size} />
    </span>;
  }
  if (provider.startsWith("node:")) {
    return <span aria-hidden data-repository-mark="node" className={`inline-flex shrink-0 text-ink-2 ${className}`}>
      <Icon name="machine" size={size} />
    </span>;
  }
  return null;
}
