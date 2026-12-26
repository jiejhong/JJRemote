# Session files and artifacts (read-only)

JJRemote does not scan the machine, project tree, agent profile, or chat text for file paths. The host administrator explicitly publishes a curated **export directory** for one LabSession or one exact existing native session. No root configuration means no visible files.

## Configure an authorized export directory

Create a separate local directory containing only finished artifacts that may be shared with the selected session's viewers. Do not point the tool at a repository, home directory, agent profile, credentials, desktop root, or arbitrary working directory. Authorization includes the allowed files subsequently placed in that directory: review those files and use local filesystem permissions to restrict who may modify them. Filename and type filters are additional safety measures, not a general DLP or malware scanner.

Save an absolute private configuration file; on Linux/macOS set mode `0600`, on Windows keep it in a directory protected by your account ACL. Pass `-artifact-config <absolute-config-file>` when launching the host. The existing `-existing-profile-config` remains independently required for external native catalogs. No new network listener, secret URL or filesystem permission is created. Restarting the host reloads this allowlist and invalidates previously issued entry handles.

Example (replace the paths and exact IDs with your own locally verified values):

```json
{
  "roots": [
    {
      "id": "lab-outputs",
      "label": "Research exports",
      "sessionId": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "path": "/path/to/curated/lab-exports"
    },
    {
      "id": "native-outputs",
      "label": "Native session exports",
      "engine": "codex",
      "profileScopeId": "existing-codex",
      "nativeSessionId": "10000000-0000-4000-8000-000000000101",
      "path": "/path/to/curated/native-exports"
    }
  ]
}
```

Windows uses JSON-escaped absolute paths, e.g. `"D:\\Exports\\Run-01"`. A LabSession root may additionally specify exact `engine`, managed `profileScopeId` (`jjremote-codex`, `jjremote-opencode`, or `jjremote-claude`), `nativeSessionId` to allow that managed native connection's scoped viewer. An external root has **no** `sessionId`; it matches the exact `engine/profileScopeId/nativeSessionId` of a live external observer connection. It is never implicitly exposed to other roots, profiles or sessions, including other sessions of the same engine. The principal must be authorized to the exact native scope and own the connection. Owner workbench roots are separately scoped to the exact LabSession.

## View artifacts

- Owner: select the LabSession in the研发工作台, choose `会话文件 / 产物`, and add the file panel. Instances/layout persist normally.
- Existing/managed native connection: choose `文件 / 产物` in the connected session. The browser remains read-only even in debug mode; switch back to `对话` to continue the native session.
- Navigate configured root labels and subdirectories; the list does not expose absolute filesystem paths. Choose a text/Markdown/CSV file for a plain-text preview, a raster image/video and `预览媒体`, or `下载文件`. PDF and non-macro Office document formats are attachment-only, not embedded or executed. Browser video codec support is platform-dependent.
- No upload, deletion, rename, execution, ZIP extraction, arbitrary paths, remote URL fetching, or active HTML/SVG preview. Source/configuration/credential extensions and recognized sensitive names are not listed or downloadable. Never publish secrets under an innocuous name.

## Bounds and identity

- Explicitly permitted types only: TXT/MD/CSV, PNG/JPEG/GIF/WebP, MP4/WebM/MOV, PDF/DOCX/XLSX/PPTX. Raster/video preview requires a matching recognized content signature, and the browser's supported codec. Other recognized formats are attachment-only.
- At most 64 roots; a directory is scanned up to 1,024 entries, returned in pages of 64. Refresh after directory changes; pagination is not a filesystem snapshot.
- Text preview is capped at 256 KiB; complete media previews and browser downloads are capped at 64 MiB. Larger files can be explicitly downloaded in bounded 16 MiB segments (not assembled automatically). Each content request is bounded, authenticated, non-cached, `application/octet-stream` attachment. Browser media preview uses temporary object URLs only. For files beyond 64 MiB, the UI explains that online playback/seek is unavailable, validates the exact requested byte range, displays received bytes for the current bounded request, supports cancelling or leaving the panel, and offers selection of the next segment after handing the current segment to the browser. It never automatically fetches or concatenates subsequent segments. A downloaded segment is a byte range, not necessarily a playable file; browser download completion remains the user's responsibility. Ordinary MP4/WebM cannot be assumed to be independently decodable at arbitrary byte boundaries. The current authenticated attachment endpoint does not provide a media-streaming contract, so no large-video streaming or native seek is claimed.
- HMAC-signed opaque entry IDs bind exact authorized root, path and filesystem handle identity/version. No following symlinks, Windows reparse points, special files or multi-link regular files, and no different filesystem volume. Roots replaced after start and files edited after selection fail closed; refresh to select the new version. No network share roots. Limit directory authorization to a trusted, curated export area; do not grant untrusted processes mount/administrative privileges or permission to modify it.

## Verification boundary

The automated browser test uses generated color image/silent video fixtures, a plain-text report, attachment, and exact synthetic external sessions. It exercises scoped read access, foreign connection/entry rejection, no unapproved path and no mutation, pagination, range bounds, image/video decoding where the browser supports the codec, and mobile tab navigation. It does not use personal agent sessions, credentials, work documents, or actual devices. Real deployment requires separately selecting and authorizing the intended host's export directory, native ID and permitted viewers.
