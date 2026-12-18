# codemode-stubs v1 sha256:4f1c0a5e9b3d7c2a6e8f0b1d3c5a7e9f2b4d6f8a0c1e3a5c7e9b1d3f5a7c9e0b
from typing import Literal, NotRequired, TypedDict, overload
GiteaPullRequestReadGetResult = TypedDict("GiteaPullRequestReadGetResult", {"merged": bool, "number": int, "title": str})
GiteaPullRequestReadGetFilesResultItem = TypedDict("GiteaPullRequestReadGetFilesResultItem", {"additions": int, "filename": str})
@overload
def gitea_pull_request_read(*, index: int, method: Literal["get"], owner: str, repo: str) -> GiteaPullRequestReadGetResult: ...
@overload
def gitea_pull_request_read(*, index: int, method: Literal["get_files"], owner: str, repo: str) -> list[GiteaPullRequestReadGetFilesResultItem]: ...
