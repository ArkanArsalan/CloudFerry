import { LinkPreview } from "./api";
import { FileList } from "./ui";
import { Icon } from "./icons";
import { useCloud } from "./cloudContext";

export const sizeOnlyWarning = (cloud: string) =>
  `Your ${cloud} could not tell whether some files are the same; CloudFerry will compare them by downloading them first. This can take a while.`;

/** Upload / download / kept-twice counts with the (capped) file names behind them. */
export function PreviewBody(props: { preview: LinkPreview; compact?: boolean }) {
  const { preview: pv, compact } = props;
  const { name: cloud } = useCloud();
  const replaced = pv.replaced_count ?? 0;
  const nothing = pv.upload_count + pv.download_count + replaced + pv.rename_count === 0;
  return (
    <div className="preview-body">
      {pv.size_only && (
        <p className="notice warn" role="note"><Icon name="warning" size={18} /><span>{sizeOnlyWarning(cloud)}</span></p>
      )}
      {nothing ? (
        <p className="muted">Nothing to copy: both sides already match{pv.identical > 0 ? ` (${pv.identical} identical files)` : ""}.</p>
      ) : (
        <div className={compact ? "counts compact" : "counts"}>
          <div><Icon name="upload" size={18} /><b>{pv.upload_count}</b><span>Upload to {cloud}</span></div>
          <div><Icon name="download" size={18} /><b>{pv.download_count}</b><span>Download to this computer</span></div>
          {replaced > 0 && <div><Icon name="conflict" size={18} /><b>{replaced}</b><span>Replaced by a newer version (older kept in the trash)</span></div>}
          <div><Icon name="conflict" size={18} /><b>{pv.rename_count}</b><span>Kept twice (both versions saved)</span></div>
        </div>
      )}
      <FileList title="Files to upload" names={pv.uploads ?? []} total={pv.upload_count} />
      <FileList title="Files to download" names={pv.downloads ?? []} total={pv.download_count} />
      <FileList title="Files replaced by a newer version (the older one goes to the trash)"
        names={(pv.replaced ?? []).map((r) => `${r.path}  (newer: ${r.newer === "local" ? "this computer" : "cloud"})`)} total={replaced} />
      <FileList title="Files kept twice" names={(pv.renames ?? []).map((r) => `${r.path}  →  ${r.local_becomes}`)} total={pv.rename_count} />
    </div>
  );
}
