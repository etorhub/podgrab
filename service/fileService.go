package service

import (
	"archive/tar"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/etorhub/podgrab/db"
)

func Download(link, episodeTitle, podcastName, podcastID, itemID, prefix string) (string, error) {
	if link == "" {
		return "", errors.New("Download path empty")
	}
	ext := linkExtension(link, ".mp3")
	folder := createDataFolderIfNotExists(podcastName, podcastID)
	siblings, err := siblingPlainFileNames(podcastID, itemID, ext)
	if err != nil {
		return "", err
	}
	fileName := episodeFileName(episodeTitle, itemID, prefix, ext, siblings)
	return downloadToFile(link, path.Join(folder, fileName), true)
}

func siblingPlainFileNames(podcastID, itemID, ext string) ([]string, error) {
	if podcastID == "" {
		return nil, nil
	}
	var items []db.PodcastItem
	if err := db.GetAllPodcastItemsByPodcastId(podcastID, &items); err != nil {
		return nil, err
	}
	setting := db.GetOrCreateSetting()
	names := make([]string, 0, len(items))
	for i := range items {
		other := &items[i]
		if other.ID == itemID {
			continue
		}
		names = append(names, plainEpisodeFileName(other.Title, other.ID, GetPodcastPrefix(other, setting), linkExtension(other.FileURL, ext)))
	}
	return names, nil
}

func GetPodcastLocalImagePath(link, podcastName, podcastID string) string {
	fileName := getFileName(link, "folder", "", ".jpg")
	folder := createDataFolderIfNotExists(podcastName, podcastID)

	finalPath := path.Join(folder, fileName)
	return finalPath
}

func CreateNfoFile(podcast *db.Podcast) error {
	fileName := "album.nfo"
	folder := createDataFolderIfNotExists(podcast.Title, podcast.ID)

	finalPath := path.Join(folder, fileName)

	type NFO struct {
		XMLName xml.Name `xml:"album"`
		Title   string   `xml:"title"`
		Type    string   `xml:"type"`
		Thumb   string   `xml:"thumb"`
	}

	toSave := NFO{
		Title: podcast.Title,
		Type:  "Broadcast",
		Thumb: podcast.Image,
	}
	out, err := xml.MarshalIndent(toSave, " ", "  ")
	if err != nil {
		return err
	}
	toPersist := xml.Header + string(out)
	if err := os.WriteFile(finalPath, []byte(toPersist), 0644); err != nil {
		return err
	}
	changeOwnership(finalPath)
	return nil
}

func DownloadPodcastCoverImage(link, podcastName, podcastID string) (string, error) {
	if link == "" {
		return "", errors.New("Download path empty")
	}
	fileName := getFileName(link, "folder", "", ".jpg")
	folder := createDataFolderIfNotExists(podcastName, podcastID)
	return downloadToFile(link, path.Join(folder, fileName), false)
}

func DownloadImage(link, episodeId, podcastName, podcastID string) (string, error) {
	if link == "" {
		return "", errors.New("Download path empty")
	}
	fileName := getFileName(link, episodeId, episodeId, ".jpg")
	folder := createDataFolderIfNotExists(podcastName, podcastID)
	imageFolder := createFolder("images", folder)
	return downloadToFile(link, path.Join(imageFolder, fileName), false)
}

// downloadToFile stores the response at finalPath.
// An existing non-empty file is left in place. A zero-byte file is removed and fetched again.
// The body is written to a temporary file in the destination directory and renamed onto
// finalPath only after the checks pass, so a failed attempt leaves nothing at finalPath.
// rejectTextBody is set for episodes: text/html and text/plain are error pages, not audio.
func downloadToFile(link string, finalPath string, rejectTextBody bool) (string, error) {
	if kept, ok, err := existingDownload(finalPath); err != nil {
		return "", err
	} else if ok {
		return kept, nil
	}

	client := httpClient()
	req, err := getRequest(link)
	if err != nil {
		Logger.Errorw("Error creating request: "+link, err)
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		Logger.Errorw("Error getting response: "+link, err)
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		err := fmt.Errorf("download failed: status %s", resp.Status)
		Logger.Errorw(err.Error() + ": " + link)
		return "", err
	}
	if rejectTextBody && rejectedTextContent(resp.Header.Get("Content-Type")) {
		err := fmt.Errorf("download failed: content type %s", resp.Header.Get("Content-Type"))
		Logger.Errorw(err.Error() + ": " + link)
		return "", err
	}

	tmp, err := os.CreateTemp(filepath.Dir(finalPath), ".podgrab-download-*")
	if err != nil {
		Logger.Errorw("Error creating file"+link, err)
		return "", err
	}
	tmpName := tmp.Name()
	success := false
	defer func() {
		tmp.Close()
		if !success {
			os.Remove(tmpName)
		}
	}()

	written, err := io.Copy(tmp, resp.Body)
	if err != nil {
		Logger.Errorw("Error saving file"+link, err)
		return "", err
	}
	if written == 0 {
		err := errors.New("download failed: empty body")
		Logger.Errorw(err.Error() + ": " + link)
		return "", err
	}
	// Match os.Create's mode. CreateTemp uses 0600, which a media scanner running as another user cannot read.
	if err := tmp.Chmod(0644); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, finalPath); err != nil {
		return "", err
	}
	success = true
	changeOwnership(finalPath)
	return finalPath, nil
}

func existingDownload(finalPath string) (string, bool, error) {
	info, err := os.Stat(finalPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	if info.Size() == 0 {
		if err := os.Remove(finalPath); err != nil {
			return "", false, err
		}
		return "", false, nil
	}
	changeOwnership(finalPath)
	return finalPath, true, nil
}

func rejectedTextContent(contentType string) bool {
	if contentType == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return mediaType == "text/html" || mediaType == "text/plain"
}

// chownPath applies a user and group to a path. Tests replace it so ownership
// can be asserted without permission to call os.Chown.
var chownPath = os.Chown

// getenv reads one environment variable. Tests replace it to record the names
// the ownership helper actually reads.
var getenv = os.Getenv

// changeOwnership gives path to the PUID and PGID pair when both are integers.
// An unset or incomplete pair leaves the file owned by the process. A failed
// chown is logged and does not fail the caller.
func changeOwnership(path string) {
	uid, gid, ok := configuredOwner()
	if !ok {
		return
	}
	if err := chownPath(path, uid, gid); err != nil {
		Logger.Errorw("Could not change ownership of " + path + ": " + err.Error())
	}
}

// configuredOwner reads PUID and PGID. Both must parse as integers.
func configuredOwner() (int, int, bool) {
	uid, errUID := strconv.Atoi(getenv("PUID"))
	gid, errGID := strconv.Atoi(getenv("PGID"))
	if errUID != nil || errGID != nil {
		return 0, 0, false
	}
	return uid, gid, true
}

func DeleteFile(filePath string) error {
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(filePath); err != nil {
		return err
	}
	return nil
}
func FileExists(filePath string) bool {
	_, err := os.Stat(filePath)
	return err == nil

}

func GetAllBackupFiles() ([]string, error) {
	var files []string
	folder := createConfigFolderIfNotExists("backups")
	err := filepath.Walk(folder, func(path string, info os.FileInfo, err error) error {
		if !info.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	return files, err
}

func GetFileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func deleteOldBackup() {
	files, err := GetAllBackupFiles()
	if err != nil {
		return
	}
	if len(files) <= 5 {
		return
	}

	toDelete := files[5:]
	for _, file := range toDelete {
		fmt.Println(file)
		DeleteFile(file)
	}
}

func GetFileSizeFromUrl(url string) (int64, error) {
	resp, err := http.Head(url)
	if err != nil {
		return 0, err
	}

	// Is our request ok?

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("Did not receive 200")
	}

	size, err := strconv.Atoi(resp.Header.Get("Content-Length"))
	if err != nil {
		return 0, err
	}

	return int64(size), nil
}

func CreateBackup() (string, error) {

	backupFileName := "podgrab_backup_" + time.Now().Format("2006.01.02_150405") + ".tar.gz"
	folder := createConfigFolderIfNotExists("backups")
	configPath := os.Getenv("CONFIG")
	tarballFilePath := path.Join(folder, backupFileName)
	file, err := os.Create(tarballFilePath)
	if err != nil {
		return "", errors.New(fmt.Sprintf("Could not create tarball file '%s', got error '%s'", tarballFilePath, err.Error()))
	}
	defer file.Close()
	defer changeOwnership(tarballFilePath)

	dbPath := path.Join(configPath, "podgrab.db")
	_, err = os.Stat(dbPath)
	if err != nil {
		return "", errors.New(fmt.Sprintf("Could not find db file '%s', got error '%s'", dbPath, err.Error()))
	}
	gzipWriter := gzip.NewWriter(file)
	defer gzipWriter.Close()

	tarWriter := tar.NewWriter(gzipWriter)
	defer tarWriter.Close()

	err = addFileToTarWriter(dbPath, tarWriter)
	if err == nil {
		deleteOldBackup()
	}
	return backupFileName, err
}

func addFileToTarWriter(filePath string, tarWriter *tar.Writer) error {
	file, err := os.Open(filePath)
	if err != nil {
		return errors.New(fmt.Sprintf("Could not open file '%s', got error '%s'", filePath, err.Error()))
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return errors.New(fmt.Sprintf("Could not get stat for file '%s', got error '%s'", filePath, err.Error()))
	}

	header := &tar.Header{
		Name:    filePath,
		Size:    stat.Size(),
		Mode:    int64(stat.Mode()),
		ModTime: stat.ModTime(),
	}

	err = tarWriter.WriteHeader(header)
	if err != nil {
		return errors.New(fmt.Sprintf("Could not write header for file '%s', got error '%s'", filePath, err.Error()))
	}

	_, err = io.Copy(tarWriter, file)
	if err != nil {
		return errors.New(fmt.Sprintf("Could not copy the file '%s' data to the tarball, got error '%s'", filePath, err.Error()))
	}

	return nil
}

// httpClient is the factory used for episode and image downloads.
// Tests replace it so a failed response can be served without calling the network.
var httpClient = func() *http.Client {
	return &http.Client{
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			return nil
		},
	}
}

func getRequest(url string) (*http.Request, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}

	setting := db.GetOrCreateSetting()
	if len(setting.UserAgent) > 0 {
		req.Header.Add("User-Agent", setting.UserAgent)
	}

	return req, nil
}

func createFolder(folder string, parent string) string {
	name := sanitizeComponent(folder)
	if !usableComponent(name) {
		name = "folder"
	}
	return mkdirComponent(name, parent)
}

func mkdirComponent(name, parent string) string {
	folderPath := path.Join(parent, name)
	if _, err := os.Stat(folderPath); os.IsNotExist(err) {
		os.MkdirAll(folderPath, 0777)
		changeOwnership(folderPath)
	}
	return folderPath
}

func createDataFolderIfNotExists(title, podcastID string) string {
	return mkdirComponent(resolvedShowDirectory(title, podcastID), os.Getenv("DATA"))
}

// podcastDirectory is the show folder downloads, covers, album notes, and
// deletion use: DATA plus one resolved component.
func podcastDirectory(title, podcastID string) string {
	return path.Join(os.Getenv("DATA"), resolvedShowDirectory(title, podcastID))
}

// resolvedShowDirectory keeps the sanitized title for the show that already
// owns it. A later show with the same sanitized name gets a short suffix from
// its id, so the two do not share folder.jpg or episode files.
//
// A show whose episode files are already in the plain directory stays there.
// That includes a library that already stored two shows in one folder. Nothing
// is moved. The suffix directory, once created, is kept across restarts.
func resolvedShowDirectory(title, podcastID string) string {
	plain := showDirectoryName(title, podcastID)
	if podcastID == "" || db.DB == nil {
		return plain
	}
	suffix := suffixedShowDirectory(plain, podcastID)
	// Files already stored under the plain name stay there, including a library
	// that shared one directory. A dedicated suffix directory wins only when
	// this show has nothing in the plain directory.
	stored, err := podcastStoredInDirectory(podcastID, plain)
	if err == nil && stored {
		return plain
	}
	if suffix != plain && showDirectoryExists(suffix) {
		return suffix
	}
	if err != nil {
		Logger.Errorw("show directory lookup failed", err)
		return plain
	}
	taken, err := plainShowNameTaken(podcastID, plain)
	if err != nil {
		Logger.Errorw("show directory lookup failed", err)
		return plain
	}
	if taken {
		return suffix
	}
	return plain
}

func showDirectoryExists(name string) bool {
	data := os.Getenv("DATA")
	if data == "" || name == "" {
		return false
	}
	info, err := os.Stat(path.Join(data, name))
	return err == nil && info.IsDir()
}

func podcastStoredInDirectory(podcastID, dirName string) (bool, error) {
	data := os.Getenv("DATA")
	if data == "" || podcastID == "" || dirName == "" {
		return false, nil
	}
	var items []db.PodcastItem
	if err := db.GetAllPodcastItemsByPodcastId(podcastID, &items); err != nil {
		return false, err
	}
	root := path.Join(data, dirName)
	for i := range items {
		if pathInDirectory(items[i].DownloadPath, root) || pathInDirectory(items[i].LocalImage, root) {
			return true, nil
		}
	}
	return false, nil
}

// plainShowNameTaken reports whether a different podcast already uses the
// sanitized directory. A podcast that has its own suffix directory does not
// hold the plain name, unless its files are already stored there.
func plainShowNameTaken(podcastID, plain string) (bool, error) {
	var podcasts []db.Podcast
	if err := db.GetAllPodcasts(&podcasts, "created_at"); err != nil {
		return false, err
	}
	var self *db.Podcast
	for i := range podcasts {
		if podcasts[i].ID == podcastID {
			self = &podcasts[i]
			break
		}
	}
	for i := range podcasts {
		other := &podcasts[i]
		if other.ID == podcastID {
			continue
		}
		if showDirectoryName(other.Title, other.ID) != plain {
			continue
		}
		stored, err := podcastStoredInDirectory(other.ID, plain)
		if err != nil {
			return false, err
		}
		if stored {
			return true, nil
		}
		// An empty suffix means there is no separate directory to recognize.
		otherDir := suffixedShowDirectory(plain, other.ID)
		if otherDir != plain && showDirectoryExists(otherDir) {
			continue
		}
		if self == nil || showClaimsPlainName(other, self) {
			return true, nil
		}
	}
	return false, nil
}

// showClaimsPlainName is true when other was added before self, so other keeps
// the unsuffixed directory. Equal timestamps use the id so the choice stays put.
func showClaimsPlainName(other, self *db.Podcast) bool {
	if other.CreatedAt.Before(self.CreatedAt) {
		return true
	}
	if other.CreatedAt.After(self.CreatedAt) {
		return false
	}
	return other.ID < self.ID
}

func pathInDirectory(filePath, dir string) bool {
	if filePath == "" || dir == "" {
		return false
	}
	filePath = path.Clean(filePath)
	dir = path.Clean(dir)
	if filePath == dir {
		return true
	}
	return strings.HasPrefix(filePath, dir+"/")
}

func createConfigFolderIfNotExists(folder string) string {
	dataPath := os.Getenv("CONFIG")
	return createFolder(folder, dataPath)
}

func deletePodcastFolder(podcastID, title string) error {
	return os.RemoveAll(podcastDirectory(title, podcastID))
}
