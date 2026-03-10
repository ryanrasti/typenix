import * as vscode from "vscode";

export function setupStatusBar(): vscode.Disposable {
    const statusBarItem = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Right, 100);
    statusBarItem.text = "$(beaker) typenix";
    statusBarItem.tooltip = "TypeNix Language Server";
    statusBarItem.command = "typenix.showMenu";
    statusBarItem.backgroundColor = new vscode.ThemeColor("statusBarItem.warningBackground");
    statusBarItem.show();
    return statusBarItem;
}
