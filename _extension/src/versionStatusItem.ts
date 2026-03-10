import * as vscode from "vscode";
import { jsTsLanguageModes } from "./util";

export function setupVersionStatusItem(
    version: string,
): vscode.Disposable {
    const statusItem = vscode.languages.createLanguageStatusItem("typenix.version", jsTsLanguageModes);
    statusItem.name = "TypeNix version";
    statusItem.detail = "TypeNix version";
    statusItem.text = version;
    return statusItem;
}
