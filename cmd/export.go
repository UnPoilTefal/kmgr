package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/UnPoilTefal/kmgr/internal/config"
)

var exportFile string

// chmodFile est remplaçable dans les tests.
var chmodFile = (*os.File).Chmod

var exportCmd = &cobra.Command{
	Use:   "export <context>",
	Short: "Exporte un kubeconfig vers un fichier ou stdout",
	Long: `Exporte le kubeconfig correspondant au contexte donné.

Sans --file, écrit le contenu brut sur stdout (mode pipe) :
  kmgr export john@prod | kubectl apply --kubeconfig /dev/stdin -f manifest.yaml
  kmgr export john@prod > /tmp/kubeconfig.yaml

Avec --file, écrit vers le fichier destination avec les permissions 0600
(avertissement si elles ne peuvent pas être appliquées) :
  kmgr export john@prod --file ./kubeconfig-prod.yaml`,
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: completeContexts,
	RunE:              runExport,
}

func runExport(_ *cobra.Command, args []string) error {
	ctxName := args[0]

	_, configsDir, _ := config.Dirs()
	srcFile := filepath.Join(configsDir, fmt.Sprintf("kubeconfig_%s.yaml", ctxName))

	if _, err := os.Stat(srcFile); os.IsNotExist(err) {
		return fmt.Errorf("fichier non trouvé : %s", srcFile)
	}

	data, err := os.ReadFile(srcFile)
	if err != nil {
		return fmt.Errorf("erreur de lecture : %w", err)
	}

	if exportFile == "" {
		// Silent, pipeable output — write raw content to stdout.
		_, err = os.Stdout.Write(data)
		return err
	}

	chmodWarn, err := writeExport(exportFile, data)
	if err != nil {
		return fmt.Errorf("erreur d'écriture : %w", err)
	}
	if chmodWarn != "" {
		warn(fmt.Sprintf("permissions 0600 non appliquées sur %s : %s", exportFile, chmodWarn))
	}
	ok(fmt.Sprintf("Exporté : %s → %s", ctxName, exportFile))
	return nil
}

// writeExport écrit data dans path, en suivant un lien symbolique. Hors Windows,
// les droits d'un fichier ordinaire sont ramenés à 0600 avant l'écriture des
// identifiants : le mode passé à l'ouverture ne vaut que pour un fichier créé.
// Une cible non ordinaire (/dev/null) garde les siens. Comme dans
// config.MergeAll, un échec de cette réduction n'est pas fatal : il est rendu
// dans chmodWarn.
func writeExport(path string, data []byte) (chmodWarn string, err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()

	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" && fi.Mode().IsRegular() {
		chmodWarn = restrict(f)
	}

	_, err = f.Write(data)
	return chmodWarn, err
}

// restrict ramène f à 0600 et décrit ce qui l'en empêche, le cas échéant.
func restrict(f *os.File) string {
	if err := chmodFile(f, 0600); err != nil {
		return err.Error()
	}
	// Certains montages (drvfs sous WSL2) peuvent accepter chmod sans l'appliquer.
	fi, err := f.Stat()
	if err != nil {
		return err.Error()
	}
	if perm := fi.Mode().Perm(); perm&0077 != 0 {
		return fmt.Sprintf("le fichier reste en %04o", perm)
	}
	return ""
}

func init() {
	exportCmd.Flags().StringVarP(&exportFile, "file", "f", "", "Fichier de destination (défaut: stdout)")
	rootCmd.AddCommand(exportCmd)
}
