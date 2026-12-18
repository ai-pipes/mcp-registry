# codemode-stubs v1 sha256:4f1c0a5e9b3d7c2a6e8f0b1d3c5a7e9f2b4d6f8a0c1e3a5c7e9b1d3f5a7c9e0b
from typing import Literal, NotRequired, TypedDict, overload
MyGitGetRepoArgsFilter = TypedDict("MyGitGetRepoArgsFilter", {"owner": str, "topics": NotRequired[list[str]]})
MyGitGetRepoResultDefaultVisibility = Literal["public", "private", "internal"]
MyGitGetRepoResultMaintainersItem = TypedDict("MyGitGetRepoResultMaintainersItem", {"id": NotRequired[int], "login": str})
MyGitGetRepoResultMilestone = TypedDict("MyGitGetRepoResultMilestone", {"due": NotRequired[str | None], "title": str})
MyGitGetRepoResultStatsOption1 = TypedDict("MyGitGetRepoResultStatsOption1", {"stars": int})
MyGitGetRepoResult = TypedDict("MyGitGetRepoResult", {"anything": NotRequired[object], "class": NotRequired[Literal["public", "private", 1, True, None]], "content-type": Literal["a\"b\n\\c \u00e9"], "default_visibility": NotRequired[MyGitGetRepoResultDefaultVisibility], "extra": NotRequired[dict[str, object]], "headers": dict[str, str], "maintainers": NotRequired[list[MyGitGetRepoResultMaintainersItem]], "milestone": NotRequired[MyGitGetRepoResultMilestone | None], "name": str, "owner": MyGitGetRepoResultMaintainersItem, "size": NotRequired[int | str], "stats": NotRequired[MyGitGetRepoResultStatsOption1 | list[int]], "visibility": NotRequired[MyGitGetRepoResultDefaultVisibility]})
def my_git_get_repo(*, class_: str = ..., filter: MyGitGetRepoArgsFilter, label_ids_: list[int] = ..., weird: object = ...) -> MyGitGetRepoResult: ...
